package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"

	"github.com/GT-Drehmal/avSYS/internal/controller"
	"github.com/GT-Drehmal/avSYS/internal/sshgw"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// AuthorizeWorkspace implements sshgw.Authorizer: shells and files need the
// operator role.
func (s *Server) AuthorizeWorkspace(ctx context.Context, u *store.User, orgSlug, server string) (string, error) {
	denied := errors.New("No server named " + server + "." + orgSlug + ", or you do not have shell access to it.")
	org, err := s.Store.OrgBySlug(ctx, orgSlug)
	if err != nil {
		return "", denied
	}
	role, err := s.roleIn(ctx, u, org)
	if err != nil || !role.AtLeast(store.RoleOperator) {
		return "", denied
	}
	namespace := s.Namespace(org.Slug)
	mc := &avsysv1.MinecraftServer{}
	if err := s.Client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: server}, mc); err != nil {
		return "", denied
	}
	// No new shells or file transfers while a restore rewrites the files.
	if op := s.ops.current(namespace, server); op != nil && rewrites(op.Kind) {
		doing := "restored"
		switch op.Kind {
		case kindCreate:
			doing = "made from a snapshot"
		case kindDeleteServer:
			doing = "deleted"
		case kindImport:
			doing = "imported"
		case kindArchive:
			doing = "archived"
		case kindUnarchive:
			doing = "unarchived"
		}
		return "", errors.New(server + "." + orgSlug + " is being " + doing + ". Try again when that has finished.")
	}
	if controller.Archived(mc) {
		return "", errors.New(server + "." + orgSlug + " is archived. Unarchive it first.")
	}
	// Nor while a move that did not finish waits for its files: what was
	// written now would be lost to the restore that finishes it.
	if err := halfMoved(mc); err != nil {
		return "", errors.New(server + "." + orgSlug + " is waiting for its move to finish. Restore its snapshot from its Backups page first.")
	}
	return namespace, nil
}

// terminal bridges a browser terminal to a shell in the server's workspace.
// Binary frames carry terminal bytes in both directions; text frames from the
// browser are JSON control messages (resize).
func (s *Server) terminal(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, mc, err := s.server(r, u, store.RoleOperator)
	if err != nil {
		return err
	}
	if op := s.ops.current(a.Namespace, mc.Name); op != nil && rewrites(op.Kind) {
		return heldBy(op.Kind)
	}
	if err := halfMoved(mc); err != nil {
		return err
	}
	// Accept checks that the Origin header matches the Host, which is what
	// stops other sites from opening this socket with the user's cookie.
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return nil
	}
	defer ws.CloseNow()
	ws.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	fail := func(msg string) error {
		_ = ws.Write(ctx, websocket.MessageBinary, []byte("\r\n\x1b[31m"+msg+"\x1b[0m\r\n"))
		_ = ws.Close(websocket.StatusInternalError, "")
		return nil
	}
	conn, err := s.Gateway.DialWorkspace(ctx, a.Namespace, mc.Name)
	if err != nil {
		return fail("The workspace is not reachable right now. The server may be restarting.")
	}
	defer conn.Close()
	session, err := conn.NewSession()
	if err != nil {
		return fail("Could not open a shell.")
	}
	defer session.Close()

	_ = session.Setenv("AVSYS_USER", u.Username)
	if err := session.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{}); err != nil {
		return fail("Could not allocate a terminal.")
	}
	stdin, _ := session.StdinPipe()
	stdout, _ := session.StdoutPipe()
	if err := session.Shell(); err != nil {
		return fail("Could not start a shell.")
	}
	s.audit(ctx, u, a.Org, "terminal.open", mc.Name, "")
	go s.WorkspaceOpened(ctx, a.Namespace, mc.Name)

	go func() {
		defer cancel()
		buf := make([]byte, 32*1024)
		for {
			n, err := stdout.Read(buf)
			if n > 0 {
				if ws.Write(ctx, websocket.MessageBinary, buf[:n]) != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		defer cancel()
		for {
			typ, data, err := ws.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageBinary {
				if _, err := stdin.Write(data); err != nil {
					return
				}
				continue
			}
			var msg struct {
				Type       string
				Cols, Rows int
			}
			if json.Unmarshal(data, &msg) == nil && msg.Type == "resize" && msg.Cols > 0 && msg.Rows > 0 {
				_ = session.WindowChange(msg.Rows, msg.Cols)
			}
		}
	}()
	<-ctx.Done()
	// The browser has usually gone already, so a failed close is expected.
	_ = ws.Close(websocket.StatusNormalClosure, "")
	return nil
}

// workspacePool keeps one SFTP connection per server around between file
// requests, so browsing a directory tree does not pay for an SSH handshake on
// every click.
type workspacePool struct {
	gateway *sshgw.Gateway
	mu      sync.Mutex
	conns   map[string]*pooledSFTP
}

type pooledSFTP struct {
	ssh  *ssh.Client
	sftp *sftp.Client
	// lastUsed is when anything last went over it, in Unix nanoseconds: a
	// long upload or download keeps it in use however long it takes.
	lastUsed *atomic.Int64
}

func (c *pooledSFTP) idle() time.Duration {
	return time.Since(time.Unix(0, c.lastUsed.Load()))
}

const sftpIdle = 2 * time.Minute

func newWorkspacePool(g *sshgw.Gateway) *workspacePool {
	p := &workspacePool{gateway: g, conns: map[string]*pooledSFTP{}}
	go func() {
		for range time.Tick(30 * time.Second) {
			p.mu.Lock()
			for key, c := range p.conns {
				if c.idle() > sftpIdle {
					go c.close()
					delete(p.conns, key)
				}
			}
			p.mu.Unlock()
		}
	}()
	return p
}

// close ends the connection. The transport goes first: a pod on a node that
// stopped answering never answers the SFTP session's goodbye, and anything
// still waiting on it is let go by the transport closing under it.
func (c *pooledSFTP) close() {
	if c.ssh != nil {
		c.ssh.Close()
	}
	c.sftp.Close()
}

// drop forgets the kept connection to a server's workspace, as for one
// whose pod was made again on another node.
func (p *workspacePool) drop(namespace, server string) {
	if p == nil {
		return
	}
	key := namespace + "/" + server
	p.mu.Lock()
	c := p.conns[key]
	delete(p.conns, key)
	p.mu.Unlock()
	if c != nil {
		go c.close()
	}
}

// probeWait is how long a kept connection has to answer before it is taken
// to be to a pod that is gone. A pod on a node that stopped answering does
// not say so: without a limit, the look would wait for it for ever.
var probeWait = 5 * time.Second

// answers says whether a kept connection still reaches its workspace.
func (c *pooledSFTP) answers() bool {
	done := make(chan error, 1)
	go func() {
		_, err := c.sftp.Getwd()
		done <- err
	}()
	select {
	case err := <-done:
		return err == nil
	case <-time.After(probeWait):
		return false
	}
}

var errNoWorkspaces = errors.New("this panel has no SSH gateway to reach server files through")

func (p *workspacePool) get(ctx context.Context, namespace, server string) (*sftp.Client, error) {
	return p.connect(ctx, namespace, server, p.gateway.DialWorkspace)
}

// getNow is get without waiting for a workspace whose pod is not up yet.
func (p *workspacePool) getNow(ctx context.Context, namespace, server string) (*sftp.Client, error) {
	return p.connect(ctx, namespace, server, p.gateway.DialWorkspaceNow)
}

func (p *workspacePool) connect(ctx context.Context, namespace, server string, dial func(context.Context, string, string) (*ssh.Client, error)) (*sftp.Client, error) {
	key := namespace + "/" + server
	p.mu.Lock()
	c := p.conns[key]
	p.mu.Unlock()
	if c != nil {
		// A cheap round trip tells a live connection from one whose pod is
		// gone. It is made without holding the pool, so that one server's
		// pod that does not answer holds up no other server's files.
		if c.answers() {
			c.lastUsed.Store(time.Now().UnixNano())
			return c.sftp, nil
		}
		p.mu.Lock()
		if p.conns[key] == c {
			delete(p.conns, key)
		}
		p.mu.Unlock()
		go c.close()
	}

	// A panel run without its SSH gateway, as in tests, reaches no workspace.
	if p.gateway == nil {
		return nil, errNoWorkspaces
	}
	conn, err := dial(ctx, namespace, server)
	if err != nil {
		return nil, err
	}
	sc, used, err := newSFTP(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if existing := p.conns[key]; existing != nil {
		// Another request connected first; use theirs.
		sc.Close()
		conn.Close()
		existing.lastUsed.Store(time.Now().UnixNano())
		return existing.sftp, nil
	}
	kept := &pooledSFTP{ssh: conn, sftp: sc, lastUsed: used}
	p.conns[key] = kept
	// A connection the gateway gave up on, as one to a workspace gone
	// silent, is forgotten at once, and what still waits on it let go.
	go func() {
		_ = conn.Wait()
		p.mu.Lock()
		if p.conns[key] == kept {
			delete(p.conns, key)
		}
		p.mu.Unlock()
		kept.close()
	}()
	return sc, nil
}

// newSFTP is sftp.NewClient, with the time anything last went over the
// connection kept.
func newSFTP(conn *ssh.Client) (*sftp.Client, *atomic.Int64, error) {
	session, err := conn.NewSession()
	if err != nil {
		return nil, nil, err
	}
	if err := session.RequestSubsystem("sftp"); err != nil {
		session.Close()
		return nil, nil, err
	}
	w, err := session.StdinPipe()
	if err != nil {
		session.Close()
		return nil, nil, err
	}
	r, err := session.StdoutPipe()
	if err != nil {
		session.Close()
		return nil, nil, err
	}
	used := &atomic.Int64{}
	used.Store(time.Now().UnixNano())
	sc, err := sftp.NewClientPipe(usedReader{r, used}, usedWriter{w, used})
	if err != nil {
		session.Close()
		return nil, nil, err
	}
	return sc, used, nil
}

type usedReader struct {
	io.Reader
	used *atomic.Int64
}

func (u usedReader) Read(p []byte) (int, error) {
	n, err := u.Reader.Read(p)
	u.used.Store(time.Now().UnixNano())
	return n, err
}

type usedWriter struct {
	io.WriteCloser
	used *atomic.Int64
}

func (u usedWriter) Write(p []byte) (int, error) {
	u.used.Store(time.Now().UnixNano())
	return u.WriteCloser.Write(p)
}

// dataRoot is the server directory. The file API does not reach outside it.
const dataRoot = "/data"

// dataPath resolves a client-supplied path to an absolute one under dataRoot.
func dataPath(p string) (string, error) {
	full := path.Join(dataRoot, path.Clean("/"+p))
	if full != dataRoot && !strings.HasPrefix(full, dataRoot+"/") {
		return "", errBadRequest("Path is outside the server directory.")
	}
	return full, nil
}

// files resolves the request to an SFTP client and the path it names.
func (s *Server) files(r *http.Request, u *store.User) (*access, string, *sftp.Client, string, error) {
	a, server, sc, full, _, err := s.filesFor(r, u, false)
	return a, server, sc, full, err
}

// writableFiles is files for a request that changes them. It is refused
// while a restore is putting the server's files back; the caller must call
// release when its change has been made.
func (s *Server) writableFiles(r *http.Request, u *store.User) (a *access, server string, sc *sftp.Client, full string, release func(), err error) {
	return s.filesFor(r, u, true)
}

func (s *Server) filesFor(r *http.Request, u *store.User, write bool) (*access, string, *sftp.Client, string, func(), error) {
	none := func() {}
	a, mc, err := s.server(r, u, store.RoleOperator)
	if err != nil {
		return nil, "", nil, "", none, err
	}
	release := none
	if write {
		if release, err = s.changing(mc, false); err != nil {
			return nil, "", nil, "", none, err
		}
	}
	a, server, sc, full, err := s.openFiles(r, a, mc)
	if err != nil {
		release()
		return nil, "", nil, "", none, err
	}
	if write {
		// A file changed may be content: the server's folders are looked
		// at again for it.
		held := release
		release = func() {
			held()
			s.lookSoon(mc.Namespace, mc.Name)
		}
	}
	return a, server, sc, full, release, nil
}

func (s *Server) openFiles(r *http.Request, a *access, mc *avsysv1.MinecraftServer) (*access, string, *sftp.Client, string, error) {
	full, err := dataPath(r.URL.Query().Get("path"))
	if err != nil {
		return nil, "", nil, "", err
	}
	sc, err := s.workspaces.get(r.Context(), a.Namespace, mc.Name)
	if err != nil {
		s.Log.Warn("workspace unreachable", "server", mc.Name, "error", err)
		return nil, "", nil, "", &Error{Status: http.StatusBadGateway, Code: "workspace", Message: "The server's files are not reachable right now. The server may be restarting."}
	}
	return a, mc.Name, sc, full, nil
}

type fileEntry struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	Dir     bool      `json:"dir"`
	Link    bool      `json:"link,omitempty"`
	ModTime time.Time `json:"modTime"`
}

// relPath is the client-facing form of an absolute path under dataRoot.
func relPath(full string) string {
	if rel := strings.TrimPrefix(full, dataRoot); rel != "" {
		return rel
	}
	return "/"
}

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request, u *store.User) error {
	_, _, sc, full, err := s.files(r, u)
	if err != nil {
		return err
	}
	infos, err := sc.ReadDir(full)
	if err != nil {
		return fileFailed(sc, err, "open", full)
	}
	entries := make([]fileEntry, 0, len(infos))
	for _, fi := range infos {
		// A file still being sent, or one whose sending was given up on.
		if strings.Contains(fi.Name(), ".avsys-upload") {
			continue
		}
		e := fileEntry{Name: fi.Name(), Size: fi.Size(), Dir: fi.IsDir(), ModTime: fi.ModTime().UTC()}
		if fi.Mode()&fs.ModeSymlink != 0 {
			e.Link = true
			if target, err := sc.Stat(path.Join(full, fi.Name())); err == nil {
				e.Dir = target.IsDir()
			}
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Dir != entries[j].Dir {
			return entries[i].Dir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	writeJSON(w, http.StatusOK, map[string]any{"path": relPath(full), "entries": entries})
	return nil
}

func (s *Server) readFile(w http.ResponseWriter, r *http.Request, u *store.User) error {
	_, _, sc, full, err := s.files(r, u)
	if err != nil {
		return err
	}
	f, err := sc.Open(full)
	if err != nil {
		return fileFailed(sc, err, "open", full)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return fileFailed(sc, err, "open", full)
	}
	if fi.IsDir() {
		return errBadRequest("That is a directory.")
	}
	download := r.URL.Query().Has("download")
	if download {
		w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(path.Base(full)))
	}
	// Never let a file from a game server be interpreted as a web page on
	// the panel's origin: not as what it says it is, and, opened in a tab of
	// its own, with no script and an origin of its own.
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", fileCSP)
	// The game and others change these files: always looked at again.
	w.Header().Set("Cache-Control", "no-cache")
	// An image asked for to be looked at is said to be one. It is known by
	// its hash, as one that can be edited is, whatever its size: looked at
	// again, it is sent only if what it holds has changed. Its time is not
	// enough: a file can change twice in a second, or keep its time.
	if kind := imageType(full); kind != "" && !download && r.URL.Query().Has("view") {
		sum := sha256.New()
		if _, err := io.Copy(sum, f); err != nil {
			return fileFailed(sc, err, "open", full)
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return fileFailed(sc, err, "open", full)
		}
		w.Header().Set("Content-Type", kind)
		w.Header().Set("ETag", `"`+hex.EncodeToString(sum.Sum(nil)[:16])+`"`)
		http.ServeContent(w, r, "", fi.ModTime(), f)
		return nil
	}
	// One that can be edited is said by its hash, which a save sends back
	// so as not to write over a change made since it was read.
	if !download && fi.Size() <= maxEditable {
		var b bytes.Buffer
		if _, err := f.WriteTo(&b); err != nil {
			return fileFailed(sc, err, "open", full)
		}
		w.Header().Set("ETag", fileTag(b.Bytes()))
		http.ServeContent(w, r, "", fi.ModTime(), bytes.NewReader(b.Bytes()))
		return nil
	}
	http.ServeContent(w, r, "", fi.ModTime(), f)
	return nil
}

// fileCSP is what a server's file may do as a page: nothing. An SVG drawn
// as an image keeps its styles and the pictures within it.
const fileCSP = "default-src 'none'; img-src data:; style-src 'unsafe-inline'; sandbox"

// imageTypes are the images the panel shows, by their ending.
var imageTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".avif": "image/avif",
	".bmp":  "image/bmp",
	".ico":  "image/x-icon",
	".svg":  "image/svg+xml",
}

// imageType is the type of image a file is by its name, or "" for one that
// is not.
func imageType(name string) string {
	return imageTypes[strings.ToLower(path.Ext(name))]
}

// maxEditable is the biggest file the editor opens.
const maxEditable = 2 << 20

// fileTag is what a file's contents are known by: their hash.
func fileTag(data []byte) string {
	sum := sha256.Sum256(data)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// tagNow is the tag of a file as it is now, or "" for one that is not there
// or too big to edit.
func tagNow(sc *sftp.Client, full string) (string, error) {
	fi, err := sc.Stat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if fi.IsDir() || fi.Size() > maxEditable {
		return "", nil
	}
	f, err := sc.Open(full)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	var b bytes.Buffer
	if _, err := f.WriteTo(&b); err != nil {
		return "", err
	}
	return fileTag(b.Bytes()), nil
}

// maxUpload bounds what is sent in one request. Anything larger is sent in
// parts, each kept as it comes, and is bounded only by the room there is.
const maxUpload = 2 << 30

func (s *Server) writeFile(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, server, sc, full, release, err := s.writableFiles(r, u)
	if err != nil {
		return err
	}
	defer release()
	if full == dataRoot {
		return errBadRequest("Name a file to write.")
	}
	if r.URL.Query().Get("upload") != "" {
		return s.writeFilePart(w, r, u, a, server, sc, full)
	}
	// Saved from the editor, it is written only over the file it opened,
	// and is no bigger than the editor opens: one that was would have no
	// tag to be saved over next.
	limit := int64(maxUpload)
	if want := r.Header.Get("If-Match"); want != "" {
		limit = maxEditable
		lock, _ := s.saveLocks.LoadOrStore(a.Namespace+"/"+server, &sync.Mutex{})
		lock.(*sync.Mutex).Lock()
		defer lock.(*sync.Mutex).Unlock()
		now, err := tagNow(sc, full)
		if err != nil {
			return fileFailed(sc, err, "save", full)
		}
		if now == "" {
			return &Error{Status: http.StatusPreconditionFailed, Code: "removed", Message: "This file was removed since you opened it."}
		}
		if now != want {
			return &Error{Status: http.StatusPreconditionFailed, Code: "changed", Message: "This file was changed since you opened it."}
		}
	}
	// Made new, as by New file, it is not written over one already there.
	createOnly := r.Header.Get("If-None-Match") == "*"
	if createOnly {
		if fi, err := sc.Lstat(full); err == nil {
			return errExists(full, fi.IsDir())
		}
	}
	if err := placeable(sc, full); err != nil {
		return fileFailed(sc, err, "save", full)
	}
	// There must be room for it on the server's volume.
	if vfs, err := sc.StatVFS(path.Dir(full)); err == nil && r.ContentLength > 0 {
		if free := int64(vfs.Bavail) * int64(vfs.Frsize); r.ContentLength > free {
			return errNoRoom(r.ContentLength, free, "the server")
		}
	}
	// Written to a sibling temp file and renamed into place, so an upload
	// that is cut off never leaves a half-written config behind.
	tmp := full + ".avsys-upload"
	f, err := sc.Create(tmp)
	if err != nil {
		return fileFailed(sc, err, "save", full)
	}
	// Many writes in flight at once, as the temp file is removed on failure.
	h := sha256.New()
	n, err := f.ReadFromWithConcurrency(io.TeeReader(http.MaxBytesReader(w, r.Body, limit), h), 0)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && createOnly {
		// Not over one made meanwhile either: the file server's own
		// rename never replaces a file.
		if err = sc.Rename(tmp, full); err != nil {
			if said := taken(sc, full); said != nil {
				_ = sc.Remove(tmp)
				return said
			}
		}
	} else if err == nil {
		err = sc.PosixRename(tmp, full)
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) && limit == maxEditable {
			_ = sc.Remove(tmp)
			return &Error{Status: http.StatusRequestEntityTooLarge, Code: "too_large", Message: "Files over 2 MB can't be saved here. Upload the file instead."}
		}
		if errors.As(err, &tooLarge) {
			_ = sc.Remove(tmp)
			return &Error{Status: http.StatusRequestEntityTooLarge, Code: "too_large", Message: "Over 2 GB in one request: send it in parts."}
		}
		if errors.Is(err, errBodyStalled) {
			_ = sc.Remove(tmp)
			return errStalled
		}
		// Said before what was written is taken away, which would make
		// room again.
		said := notPlaced(sc, err, full)
		_ = sc.Remove(tmp)
		return said
	}
	s.audit(r.Context(), u, a.Org, "files.write", server, relPath(full))
	// The tag of what was written, for the editor's next save.
	if n <= maxEditable {
		sum := h.Sum(nil)
		w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:16])+`"`)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) makeDir(w http.ResponseWriter, r *http.Request, u *store.User) error {
	_, _, sc, full, release, err := s.writableFiles(r, u)
	if err != nil {
		return err
	}
	defer release()
	if full == dataRoot {
		return errBadRequest("Name a folder to make.")
	}
	if err := folderFree(sc, full); err != nil {
		return fileFailed(sc, err, "create", full)
	}
	if err := sc.MkdirAll(full); err != nil {
		if said := folderFree(sc, full); said != nil {
			return fileFailed(sc, said, "create", full)
		}
		return fileFailed(sc, err, "create", full)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) renameFile(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, server, sc, from, release, err := s.writableFiles(r, u)
	if err != nil {
		return err
	}
	defer release()
	// Where to, as path is: in the query.
	if !r.URL.Query().Has("to") {
		return errBadRequest(`Say where to move it: "to" in the query.`)
	}
	to, err := dataPath(r.URL.Query().Get("to"))
	if err != nil {
		return err
	}
	if from == dataRoot || to == dataRoot {
		return errBadRequest("The server directory itself cannot be moved.")
	}
	if strings.HasPrefix(to, from+"/") {
		return errBadRequest("A folder cannot be moved into itself.")
	}
	verb := "rename"
	if path.Dir(from) != path.Dir(to) {
		verb = "move"
	}
	if _, err := sc.Lstat(from); err != nil {
		return fileFailed(sc, err, verb, from)
	}
	if err := taken(sc, to); err != nil {
		return err
	}
	// Moved into a folder, the folder is there.
	if fi, err := sc.Stat(path.Dir(to)); err != nil || !fi.IsDir() {
		return errNoFolder(path.Dir(to))
	}
	if err := sc.Rename(from, to); err != nil {
		// Something put there meanwhile.
		if said := taken(sc, to); said != nil {
			return said
		}
		return fileFailed(sc, err, verb, from)
	}
	s.audit(r.Context(), u, a.Org, "files.rename", server, relPath(from)+" -> "+relPath(to))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) deleteFile(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, server, sc, full, release, err := s.writableFiles(r, u)
	if err != nil {
		return err
	}
	defer release()
	if full == dataRoot {
		return errBadRequest("The server directory itself cannot be deleted.")
	}
	if err := removeAll(sc, full); err != nil {
		return err
	}
	s.audit(r.Context(), u, a.Org, "files.delete", server, relPath(full))
	w.WriteHeader(http.StatusNoContent)
	return nil
}
