// Package sshgw is the SSH front door to server workspaces.
//
// People connect as `ssh <server>.<org>@panel` with a key from their avSYS
// account. The gateway authenticates the key, checks their role in the
// organization, and then relays the whole SSH connection to the sshd in that
// server's workspace container. Shells, scp/sftp and port forwarding (and so
// VS Code Remote SSH) all pass through untouched.
package sshgw

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/GT-Drehmal/avSYS/internal/controller"
	"github.com/GT-Drehmal/avSYS/internal/kube"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// Authorizer decides whether a user may open a workspace.
type Authorizer interface {
	// AuthorizeWorkspace returns the namespace of the named server if the user
	// may open a shell on it, and an error meant for the user otherwise.
	AuthorizeWorkspace(ctx context.Context, user *store.User, org, server string) (namespace string, err error)
}

// Opener is an Authorizer that is told of each connection to a workspace
// while it is open: ctx ends when it closes.
type Opener interface {
	WorkspaceOpened(ctx context.Context, namespace, server string)
}

type Gateway struct {
	Store  *store.Store
	Authz  Authorizer
	Dialer kube.PodDialer
	// HostKey identifies the gateway to people connecting.
	HostKey ssh.Signer
	// WorkspaceKey is the only key workspace containers accept.
	WorkspaceKey ssh.Signer
	Log          *slog.Logger
	// WorkspaceTries is how many times a workspace is dialled, a second
	// apart, while its pod may be being replaced; 0 is the usual. A panel
	// with no cluster behind it, as the browser tests run, tries once.
	WorkspaceTries int
	// timing, where set, replaces the usual waits, and limits the usual
	// limits, for tests.
	timing *timing
	limits *limits

	// open are the connections each user has open, by user ID, with the
	// fingerprint of the key each was made with, ended at once with their
	// account or the key.
	openMu sync.Mutex
	open   map[string]map[ssh.Conn]string
}

// EndUser closes every connection a user has open, as when their account
// is deleted: what they had running in a workspace is told they have gone.
func (g *Gateway) EndUser(userID string) {
	g.openMu.Lock()
	conns := g.open[userID]
	delete(g.open, userID)
	g.openMu.Unlock()
	for c := range conns {
		c.Close()
	}
}

// EndKey closes every connection a user has open with one key, as when
// they delete it.
func (g *Gateway) EndKey(userID, fingerprint string) {
	g.openMu.Lock()
	var ending []ssh.Conn
	for c, fp := range g.open[userID] {
		if fp == fingerprint {
			ending = append(ending, c)
		}
	}
	g.openMu.Unlock()
	for _, c := range ending {
		c.Close()
	}
}

// opened notes a user's connection, made with the key of fingerprint, while
// it is open, until the returned func is called.
func (g *Gateway) opened(userID, fingerprint string, c ssh.Conn) func() {
	g.openMu.Lock()
	defer g.openMu.Unlock()
	if g.open == nil {
		g.open = map[string]map[ssh.Conn]string{}
	}
	if g.open[userID] == nil {
		g.open[userID] = map[ssh.Conn]string{}
	}
	g.open[userID][c] = fingerprint
	return func() {
		g.openMu.Lock()
		defer g.openMu.Unlock()
		delete(g.open[userID], c)
		if len(g.open[userID]) == 0 {
			delete(g.open, userID)
		}
	}
}

// timing is how long the gateway waits on either side of a connection.
type timing struct {
	// askEvery is how long a side may be quiet before it is asked whether it
	// is still there, and quietMost how long before it is taken as gone.
	askEvery, quietMost time.Duration
	// closeWait is how long what one side of a channel sent just before it
	// closed is given to reach the other, when the other is not taking it.
	closeWait time.Duration
	// leftQuiet is how long a command's output may be quiet after the
	// command has exited before its session is ended, though something it
	// started still holds the output open.
	leftQuiet time.Duration
}

var usualTiming = timing{askEvery: 30 * time.Second, quietMost: 90 * time.Second, closeWait: 5 * time.Second, leftQuiet: 2 * time.Second}

func (g *Gateway) limited() limits {
	if g.limits != nil {
		return *g.limits
	}
	return usualLimits
}

func (g *Gateway) waits() timing {
	if g.timing != nil {
		return *g.timing
	}
	return usualTiming
}

// LoadOrCreateKey returns the ed25519 key stored under name, generating it on
// first use so it stays stable across restarts.
func LoadOrCreateKey(ctx context.Context, st *store.Store, name string) (ssh.Signer, error) {
	key := "ssh-key/" + name
	if stored, err := st.Setting(ctx, key); err == nil {
		return ssh.ParsePrivateKey([]byte(stored))
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, "avsys "+name)
	if err != nil {
		return nil, err
	}
	encoded := pem.EncodeToMemory(block)
	if err := st.SetSetting(ctx, key, string(encoded)); err != nil {
		return nil, err
	}
	return ssh.ParsePrivateKey(encoded)
}

// splitTarget parses the SSH user name `<server>.<org>`.
func splitTarget(user string) (server, org string, ok bool) {
	server, org, ok = strings.Cut(user, ".")
	return server, org, ok && server != "" && org != ""
}

const (
	extUserID    = "avsys-user-id"
	extUsername  = "avsys-username"
	extNamespace = "avsys-namespace"
	extServer    = "avsys-server"
	extKey       = "avsys-key"
)

func (g *Gateway) serverConfig() *ssh.ServerConfig {
	// Keys only: with no password or keyboard-interactive callback, those
	// are refused. MaxAuthTries is OpenSSH's own; keys an agent offers that
	// are not taken do not count against it until there are more than it.
	cfg := &ssh.ServerConfig{
		ServerVersion: "SSH-2.0-avSYS",
		MaxAuthTries:  6,
		PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			user, err := g.Store.UserBySSHKey(ctx, ssh.FingerprintSHA256(key))
			if err != nil {
				return nil, errors.New("unknown key")
			}
			server, org, ok := splitTarget(meta.User())
			if !ok {
				return nil, &ssh.BannerError{
					Err:     errors.New("no target"),
					Message: fmt.Sprintf("Hi %s. Connect to a server with: ssh <server>.<org>@<this host>\n", user.Username),
				}
			}
			namespace, err := g.Authz.AuthorizeWorkspace(ctx, user, org, server)
			if err != nil {
				return nil, &ssh.BannerError{Err: err, Message: err.Error() + "\n"}
			}
			return &ssh.Permissions{Extensions: map[string]string{
				extUserID: user.ID, extUsername: user.Username, extNamespace: namespace, extServer: server,
				extKey: ssh.FingerprintSHA256(key),
			}}, nil
		},
	}
	cfg.AddHostKey(g.HostKey)
	return cfg
}

// Serve accepts connections until ctx is cancelled.
//
// An address that keeps failing to sign in is turned away for a while, as
// is one with too many connections not yet signed in, or anyone while there
// are too many of those in all. What was refused is summed up in the log
// now and then, not line by line.
func (g *Gateway) Serve(ctx context.Context, ln net.Listener) error {
	cfg := g.serverConfig()
	lim := g.limited()
	d := newDoor(lim)
	context.AfterFunc(ctx, func() { ln.Close() })
	go func() {
		tick := time.NewTicker(lim.report)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				d.report(g.Log)
			}
		}
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		key := addressKey(conn.RemoteAddr())
		if !d.enter(key) {
			conn.Close()
			continue
		}
		go g.handle(ctx, conn, cfg, lim, func(signedIn bool) { d.left(key, signedIn) })
	}
}

func (g *Gateway) handle(ctx context.Context, nc net.Conn, cfg *ssh.ServerConfig, lim limits, left func(signedIn bool)) {
	defer nc.Close()
	person := heard(nc)
	_ = nc.SetDeadline(time.Now().Add(lim.handshake))
	down, downChans, downReqs, err := ssh.NewServerConn(person, cfg)
	left(err == nil)
	if err != nil {
		return
	}
	_ = nc.SetDeadline(time.Time{})
	defer down.Close()

	ext := down.Permissions.Extensions
	defer g.opened(ext[extUserID], ext[extKey], down)()
	// An account or key deleted since the key was taken, and before the
	// connection was noted for EndUser or EndKey to find, goes no further.
	if u, err := g.Store.UserBySSHKey(ctx, ext[extKey]); err != nil || u.ID != ext[extUserID] {
		return
	}
	log := g.Log.With("user", ext[extUsername], "namespace", ext[extNamespace], "server", ext[extServer])

	up, upChans, upReqs, workspace, err := g.dialWorkspace(ctx, ext[extNamespace], ext[extServer], g.WorkspaceTries)
	if err != nil {
		log.Warn("workspace unreachable", "error", err)
		go ssh.DiscardRequests(downReqs)
		refuse(downChans, "The workspace for this server is not reachable right now. The server may be restarting; try again in a moment.\r\n")
		return
	}
	defer up.Close()

	log.Info("ssh session opened", "remote", nc.RemoteAddr().String())
	if o, ok := g.Authz.(Opener); ok {
		openCtx, closed := context.WithCancel(ctx)
		defer closed()
		go o.WorkspaceOpened(openCtx, ext[extNamespace], ext[extServer])
	}
	_ = g.Store.Audit(ctx, store.AuditEntry{UserID: ext[extUserID], Action: "ssh.connect", Target: ext[extNamespace] + "/" + ext[extServer]})

	// A side that has gone without a word, as a laptop that sleeps or a pod
	// that is replaced can, is let go of, so that the other is not left
	// waiting on it.
	waits := g.waits()
	stop := make(chan struct{})
	defer close(stop)
	go watch(down, person, waits, stop)
	go watch(up, workspace, waits, stop)

	env := map[string]string{"AVSYS_USER": ext[extUsername]}
	// The relaying counts itself until it has taken the last channel, so
	// that the count cannot reach nothing while more may still be added.
	var sessions sync.WaitGroup
	sessions.Add(1)
	go relayChannels(up, downChans, env, &sessions, waits)
	go relayChannels(down, upChans, nil, nil, waits)
	go relayRequests(up, downReqs, nil)
	// The workspace's own host keys must not reach the client: it knows this
	// connection by the gateway's key.
	go relayRequests(down, upReqs, func(t string) bool { return !strings.HasPrefix(t, "hostkeys-") })

	personGone := make(chan struct{})
	workspaceGone := make(chan struct{})
	go func() { _ = down.Wait(); close(personGone) }()
	go func() { _ = up.Wait(); close(workspaceGone) }()
	select {
	case <-personGone:
		// What the person left running is told they have gone before the
		// connection to it ends.
		waitFor(&sessions, waits.closeWait+time.Second)
	case <-workspaceGone:
	case <-ctx.Done():
	}
	log.Info("ssh session closed")
}

// waitFor waits for wg, for no longer than limit.
func waitFor(wg *sync.WaitGroup, limit time.Duration) {
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(limit):
	}
}

// heardConn notes when anything last came in on a connection.
type heardConn struct {
	net.Conn
	last atomic.Int64
}

func heard(c net.Conn) *heardConn {
	h := &heardConn{Conn: c}
	h.last.Store(time.Now().UnixNano())
	return h
}

func (h *heardConn) Read(p []byte) (int, error) {
	n, err := h.Conn.Read(p)
	if n > 0 {
		h.last.Store(time.Now().UnixNano())
	}
	return n, err
}

func (h *heardConn) quiet() time.Duration {
	return time.Since(time.Unix(0, h.last.Load()))
}

// watch asks conn whether it is still there once it has been quiet for a
// while, and closes it once it has been quiet too long: anything heard on it,
// an answer or the data it sends, counts.
func watch(conn ssh.Conn, h *heardConn, waits timing, stop <-chan struct{}) {
	tick := time.NewTicker(waits.askEvery / 3)
	defer tick.Stop()
	asking := make(chan struct{}, 1)
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		quiet := h.quiet()
		if quiet >= waits.quietMost {
			conn.Close()
			return
		}
		if quiet >= waits.askEvery {
			select {
			case asking <- struct{}{}:
				go func() {
					// Every SSH implementation answers this, if only to say it
					// does not know it.
					_, _, _ = conn.SendRequest("keepalive@openssh.com", true, nil)
					<-asking
				}()
			default:
			}
		}
	}
}

// workspaceUser is who the gateway signs in to a workspace as.
var workspaceUser = "mc"

// workspaceDials is how many times a workspace is tried, a second apart,
// before it is taken as unreachable: long enough for a pod being replaced.
var workspaceDials = 15

// dialWorkspace opens an SSH connection to a server's workspace, waiting
// briefly for a pod that is being replaced. It gives the connection to the
// workspace as heard, for its silences to be watched.
func (g *Gateway) dialWorkspace(ctx context.Context, namespace, server string, tries int) (ssh.Conn, <-chan ssh.NewChannel, <-chan *ssh.Request, *heardConn, error) {
	cfg := &ssh.ClientConfig{
		User: workspaceUser,
		Auth: []ssh.AuthMethod{ssh.PublicKeys(g.WorkspaceKey)},
		// The workspace is reached over the cluster's pod network (or the API
		// server's tunnel) by pod name, and its host key is generated per pod,
		// so there is nothing stable to pin here.
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         10 * time.Second,
	}
	if tries <= 0 {
		tries = workspaceDials
	}
	var lastErr error
	for attempt := 0; attempt < tries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, nil, nil, nil, ctx.Err()
			case <-time.After(time.Second):
			}
		}
		d, err := g.dialOnce(ctx, namespace, server, cfg)
		if err != nil {
			lastErr = err
			continue
		}
		return d.conn, d.chans, d.reqs, d.nc, nil
	}
	return nil, nil, nil, nil, lastErr
}

// answerWait is how long a workspace has to answer a connection to it. The
// tunnel to a pod takes no deadlines: one that never answers would be waited
// on for ever.
var answerWait = 20 * time.Second

type dialed struct {
	conn  ssh.Conn
	chans <-chan ssh.NewChannel
	reqs  <-chan *ssh.Request
	nc    *heardConn
}

// dialOnce connects to a workspace and signs in to it, giving up on one that
// has not answered within answerWait, or as ctx ends.
func (g *Gateway) dialOnce(ctx context.Context, namespace, server string, cfg *ssh.ClientConfig) (*dialed, error) {
	ctx, cancel := context.WithTimeout(ctx, answerWait)
	defer cancel()
	var (
		mu        sync.Mutex
		nc        net.Conn
		abandoned bool
	)
	// held keeps the connection made, to be closed if it is given up on;
	// one made after that is closed at once.
	held := func(c net.Conn) bool {
		mu.Lock()
		defer mu.Unlock()
		if abandoned {
			c.Close()
			return false
		}
		nc = c
		return true
	}
	type result struct {
		d   *dialed
		err error
	}
	done := make(chan result, 1)
	go func() {
		c, err := g.Dialer.DialPod(ctx, namespace, server, controller.WorkspacePort)
		if err != nil {
			done <- result{err: err}
			return
		}
		h := heard(c)
		if !held(h) {
			done <- result{err: errors.New("given up on")}
			return
		}
		conn, chans, reqs, err := ssh.NewClientConn(h, server, cfg)
		if err != nil {
			h.Close()
			done <- result{err: err}
			return
		}
		done <- result{d: &dialed{conn, chans, reqs, h}}
	}()
	select {
	case r := <-done:
		return r.d, r.err
	case <-ctx.Done():
		mu.Lock()
		abandoned = true
		if nc != nil {
			nc.Close()
		}
		mu.Unlock()
		// Signed in just as it was given up on: let go of.
		go func() {
			if r := <-done; r.d != nil {
				r.d.conn.Close()
			}
		}()
		return nil, fmt.Errorf("the workspace did not answer: %w", ctx.Err())
	}
}

// DialWorkspace returns an SSH client connected to a server's workspace, for
// the panel's own terminal and file browser. The caller must have authorized
// the user already.
func (g *Gateway) DialWorkspace(ctx context.Context, namespace, server string) (*ssh.Client, error) {
	return g.dialClient(ctx, namespace, server, g.WorkspaceTries)
}

// DialWorkspaceNow is DialWorkspace without waiting for a pod that is not
// up yet: tried once, for what is not worth waiting for, as a server's
// picture is not.
func (g *Gateway) DialWorkspaceNow(ctx context.Context, namespace, server string) (*ssh.Client, error) {
	return g.dialClient(ctx, namespace, server, 1)
}

// dialClient is a connection of the panel's own to a workspace. One that
// goes silent, even when asked whether it is still there, as a tunnel that
// stalls or a pod on a node that stopped does, is closed: whatever is sent
// over it or waited for from it (a file, a command's output, a snapshot)
// then fails, rather than waiting for ever. A transfer that keeps moving is
// never cut off, however long it takes.
func (g *Gateway) dialClient(ctx context.Context, namespace, server string, tries int) (*ssh.Client, error) {
	conn, chans, reqs, nc, err := g.dialWorkspace(ctx, namespace, server, tries)
	if err != nil {
		return nil, err
	}
	waits := g.waits()
	stop := make(chan struct{})
	go watch(conn, nc, waits, stop)
	go func() {
		_ = conn.Wait()
		close(stop)
		if g.Log != nil && nc.quiet() >= waits.quietMost {
			g.Log.Warn("a workspace went silent; its connection was closed", "namespace", namespace, "server", server)
		}
	}()
	return ssh.NewClient(conn, chans, reqs), nil
}

// refuse accepts session channels only to say why nothing will happen.
func refuse(chans <-chan ssh.NewChannel, message string) {
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.ConnectionFailed, "workspace unreachable")
			continue
		}
		ch, reqs, err := nc.Accept()
		if err != nil {
			continue
		}
		go func() {
			for req := range reqs {
				start := req.Type == "shell" || req.Type == "exec" || req.Type == "subsystem"
				if req.WantReply {
					_ = req.Reply(start || req.Type == "pty-req" || req.Type == "env", nil)
				}
				if start {
					_, _ = ch.Stderr().Write([]byte(message))
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{1}))
					ch.Close()
				}
			}
		}()
	}
}
