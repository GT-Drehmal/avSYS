// Package api is the panel's HTTP API and the server for its web UI.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/auth"
	"github.com/GT-Drehmal/avSYS/internal/backup"
	"github.com/GT-Drehmal/avSYS/internal/kube"
	"github.com/GT-Drehmal/avSYS/internal/release"
	"github.com/GT-Drehmal/avSYS/internal/sshgw"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

type Config struct {
	// PublicURL is the address people open the panel at, without a trailing
	// slash. OAuth callbacks and invite links are built from it.
	PublicURL string
	// SSHHost and SSHPort are where the SSH gateway is reachable from outside.
	SSHHost string
	SSHPort int
	// RouterDomain, if set, has a wildcard DNS record pointing at the router,
	// and new servers default to <server>.<org>.<RouterDomain>.
	RouterDomain string
	// NamespacePrefix is prepended to an organization's slug to name its namespace.
	NamespacePrefix string
	// AllowSignups lets anyone create an account. Otherwise accounts are
	// created by the first-run setup and by accepting an invite.
	AllowSignups bool
	Providers    map[string]*auth.Provider
	// NoPasswords turns password sign-in off: everyone signs in through a
	// provider, and no password can be set or used. See CheckSignIn.
	NoPasswords bool
	// SetupCode, with NoPasswords and no account yet, is what lets the
	// first account be made through a provider: it is logged at startup,
	// so that only someone who can read the panel's log becomes its
	// administrator.
	SetupCode string
	Version   string
	// PackDir is where the panel keeps the resource packs uploaded to it,
	// by hash, to serve them. Empty, packs cannot be uploaded.
	PackDir string
	// PackURL is the address players' games fetch uploaded packs from, at
	// /packs/<sha1>.zip under it. Empty, it is PublicURL.
	PackURL string
	// PackCache is the most, in bytes, the packs kept in PackDir may take;
	// zero is no limit. Over it, the least recently served of those that
	// servers have are let go of, to be read out of their files again.
	PackCache int64
	// RouterService is the panel's own Service, which says how the panel
	// was installed, for the command that upgrades it. Empty where the
	// panel runs outside the cluster.
	RouterService types.NamespacedName
	// Deployment is the panel's own, which it changes to move itself to a
	// newer release. Empty where the panel runs outside the cluster.
	Deployment types.NamespacedName
	// CurseForgeKey is the CurseForge API key the panel was installed
	// with. One entered in the panel goes before it. With neither, nothing
	// of CurseForge is offered.
	CurseForgeKey string
	// CommandsDir is where the panel keeps the game's command trees, by
	// game version, for the console to complete commands from. Empty, they
	// are kept in memory only.
	CommandsDir string
	// TrustedProxies are the reverse proxies the panel stands behind. A
	// request from one of them is taken to come from the address it
	// forwarded for; see clientAddress. Empty: every request comes from
	// its connection's address, and forwarded-for headers are not read.
	TrustedProxies []netip.Prefix
}

type Server struct {
	Config Config
	// packFetches holds a lock per pack hash, so that a pack the panel has
	// not kept is copied in once however many ask for it at a time.
	packFetches sync.Map
	// packServed is when each pack the panel keeps was last served, by
	// hash, for letting go of the least recently served first.
	packServed sync.Map
	// proofs are the checks of Minecraft accounts that are open.
	proofs proofs
	// gameFormats is the resource pack format each game version reads, by
	// version, as found out: see packFormatOf. gameFormatLock holds the
	// panel to finding out one at a time.
	gameFormats    sync.Map
	gameFormatLock sync.Mutex
	// packsPruned is when the packs the panel keeps were last cleared of
	// those no server has; see prunePacks. Only opsTick reads and sets it.
	packsPruned time.Time
	// contentLocks holds a lock per server, by namespace/name: see lockContent.
	contentLocks sync.Map
	// found holds the panel's looks at each server's folders for content it
	// did not add, by namespace/name; lookNow asks for a look round at once.
	found   sync.Map
	lookNow chan struct{}
	// olderTries holds when an older server whose move to listed
	// dependencies failed is tried again, by namespace/name: see listOlderRound.
	olderTries sync.Map
	// recognitions are Modrinth's answers about found files, by SHA-1, and
	// foundIcons the pictures found files have of their own.
	recognitions sync.Map
	foundIcons   foundIcons
	// saveLocks holds a lock per server, by namespace/name, for a file saved
	// from the editor: looked at and written as one.
	saveLocks sync.Map
	// worldDownloads holds, by namespace/name, the servers whose world is
	// being downloaded: one download at a time, as each holds the game's
	// saves and lets them go as it ends.
	worldDownloads sync.Map
	// hostnames holds the panel to one change at a time of who may have
	// which hostname: a domain claimed, or a server given a name. A claim
	// and a server taking a name under it then cannot pass each other.
	hostnames sync.Mutex
	Store     *store.Store
	Client    client.Client
	// Reader reads the cluster as it is now, where Client may lag a change
	// by a moment. It is optional: Client is used where there is none.
	Reader client.Reader
	Kube   kubernetes.Interface
	// Metrics answers what servers and nodes are using. Nil asks the
	// cluster's metrics API, through Kube. The browser tests stand one in.
	Metrics Metrics
	// GameCommand, where set, answers the commands the usage sampler runs
	// on a server's game, in place of the game's console. The browser tests
	// stand one in.
	GameCommand func(ctx context.Context, mc *avsysv1.MinecraftServer, command string) (string, error)
	// CommandTree, where set, makes the game's command tree of a version,
	// its commands.json, in place of running the game's data generator in
	// a pod. The browser tests stand one in.
	CommandTree func(ctx context.Context, version string) ([]byte, error)
	// ContentFiles, where set, reaches a server's files to find content in,
	// in place of its workspace. The browser tests stand one in.
	ContentFiles func(ctx context.Context, namespace, name string) (ServerFiles, error)
	Dialer       kube.PodDialer
	Gateway      *sshgw.Gateway
	// Backups keeps each organization's snapshot repository.
	Backups *backup.Manager
	Events  *Hub
	Log     *slog.Logger
	// TwoFactorClock is the time two-factor codes are checked at. Nil is
	// the real time. Tests set it, so that which 30-second step a code is
	// of is theirs to say, not the clock's.
	TwoFactorClock func() time.Time
	// RecentSignIn is how long a session's own sign-in will do in place
	// of the password: see confirmIdentity. Zero is ten minutes. The
	// browser tests make it shorter, to see what comes after.
	RecentSignIn time.Duration
	// Static is the built web UI. Nil serves the API only.
	Static fs.FS
	// Upstream is how the panel reaches the services it looks things up in:
	// Modrinth, Mojang, and the sites that list each kind of server's builds.
	// Nil is the internet. The browser tests answer from files instead, so
	// that they neither depend on those services nor load them.
	Upstream http.RoundTripper
	// Downloads is how the panel downloads files of content to read what
	// they need and give. Nil is the internet, public addresses only.
	Downloads http.RoundTripper
	// Updates is whether a newer release is out, for the instance
	// administrator. Nil never says so.
	Updates *release.Checker
	// selfUpdate holds the panel to one change of its own version at a time.
	selfUpdate sync.Mutex

	catalog    *catalog
	workspaces *workspacePool
	ops        operations
	schedule   schedule
	offsite    offsite
	autoOps    autoOps
	heads      heads
	// joined is who has joined each server, read from its files now and then.
	joined joinedPlayers
	// listNameChecks is when each player on a saved list was last looked
	// up for a new name, by UUID.
	listNameChecks sync.Map
	// keptNameChecks is the same for each player a server's own lists
	// name by account, by UUID.
	keptNameChecks sync.Map
	// keptFills is when each server whose lists name players with no
	// account noted may next be looked at for them, by namespace/name.
	keptFills sync.Map
	// memberNameChecks is when each member's linked account was last
	// looked up for a new name, by UUID.
	memberNameChecks sync.Map
	// serverIcons holds each server's icon for a short while.
	serverIcons serverIcons
	// snapshotIcons holds the icons read out of snapshots, which never change.
	snapshotIcons snapshotIcons
	// packReads holds what was read of modpacks: the files each lists, and
	// its picture.
	packReads packReads
	// requests are what each user has under way, ended with their account.
	requests userRequests
	// consoles holds one lock per server, taken to type at its console.
	consoles sync.Map
	// commands are the game's command trees, by game version.
	commands commandTrees
	// mods are the commands read from running servers' help.
	mods serverCommands
	// bench is the measuring of nodes' speed.
	bench nodeBench
	// usage is what each running server's game has been using lately.
	usage usage
	// summary is the last answer of how much of the cluster is taken.
	summary summaryCache
	// ticks is how each server's game is asked how fast it ticks.
	ticks ticker
	// lines are the RCON connections kept open to games, closed as they stop.
	lines rconLines
	// gameLog, where set, follows a game's log in place of the cluster: for
	// tests.
	gameLog func(ctx context.Context, namespace, name string) (io.ReadCloser, error)
	// reach is whether the cluster can be reached.
	reach reach
	// presence is which servers members have open.
	presence presence
	// restacking holds the servers whose resource packs are being joined
	// again for their game version.
	restacking sync.Map
	// routes lists what Handler registered, as "METHOD /path". Tests use it
	// to check that no route is left without a decision on who may call it.
	routes []string
}

// Namespace returns the namespace that holds an organization's servers.
func (s *Server) Namespace(orgSlug string) string { return s.Config.NamespacePrefix + orgSlug }

// orgOfNamespace is the inverse of Namespace; ok is false for namespaces that
// do not belong to an organization.
func (s *Server) orgOfNamespace(ns string) (slug string, ok bool) {
	return strings.CutPrefix(ns, s.Config.NamespacePrefix)
}

// Error is a failure the client is meant to see.
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

func errBadRequest(format string, args ...any) error {
	return &Error{Status: http.StatusBadRequest, Code: "invalid", Message: fmt.Sprintf(format, args...)}
}

var (
	errUnauthorized = &Error{Status: http.StatusUnauthorized, Code: "unauthorized", Message: "Sign in to continue."}
	errForbidden    = &Error{Status: http.StatusForbidden, Code: "forbidden", Message: "Your role does not allow this."}
	errNotFound     = &Error{Status: http.StatusNotFound, Code: "not_found", Message: "Not found."}
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var e *Error
	switch {
	case errors.As(err, &e):
	case errors.Is(err, errBodyStalled):
		e = errStalled
	case errors.Is(err, store.ErrNotFound), apierrors.IsNotFound(err):
		e = errNotFound
	case errors.Is(err, store.ErrConflict), apierrors.IsAlreadyExists(err):
		e = &Error{Status: http.StatusConflict, Code: "conflict", Message: "That name is already taken."}
	case apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
		e = &Error{Status: http.StatusBadRequest, Code: "invalid", Message: err.Error()}
	case errors.Is(err, context.Canceled):
		return
	default:
		s.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		e = &Error{Status: http.StatusInternalServerError, Code: "internal", Message: "Something went wrong on the server."}
	}
	writeJSON(w, e.Status, e)
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		return errBadRequest("Malformed request body.")
	}
	return nil
}

type handler func(w http.ResponseWriter, r *http.Request) error
type userHandler func(w http.ResponseWriter, r *http.Request, u *store.User) error

const sessionCookie = "avsys_session"

func (s *Server) secureCookies() bool { return strings.HasPrefix(s.Config.PublicURL, "https://") }

// bearerToken returns the API token a request carries, if any.
func bearerToken(r *http.Request) string {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return strings.TrimSpace(token)
}

func (s *Server) currentUser(r *http.Request) (*store.User, error) {
	u, _, err := s.currentSession(r)
	return u, err
}

// currentSession is who a request is from, and the browser session it was
// made in: nil for a request with an API token.
func (s *Server) currentSession(r *http.Request) (*store.User, *store.Session, error) {
	if token := bearerToken(r); token != "" {
		u, err := s.Store.UserByAPIToken(r.Context(), token)
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, errUnauthorized
		}
		return u, nil, err
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil, nil, errUnauthorized
	}
	u, session, err := s.Store.SessionByToken(r.Context(), c.Value, s.sessionInfo(r, ""))
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil, errUnauthorized
	}
	return u, session, err
}

// public wraps a handler that needs no session.
func (s *Server) public(h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Browsers cannot attach a custom header to a cross-site request
		// without a CORS preflight, which this server never approves. Requiring
		// one on anything that changes state is the CSRF defence. Requests
		// carrying an API token are not using the cookie, so they are exempt.
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Avsys") == "" && bearerToken(r) == "" {
			s.fail(w, r, &Error{Status: http.StatusForbidden, Code: "csrf", Message: "Missing X-Avsys header."})
			return
		}
		if err := h(w, r); err != nil {
			s.fail(w, r, err)
		}
	})
}

// authed wraps a handler that needs a signed-in user.
func (s *Server) authed(h userHandler) http.Handler {
	return s.public(func(w http.ResponseWriter, r *http.Request) error {
		u, session, err := s.currentSession(r)
		if err != nil {
			return err
		}
		ctx, done := s.requests.add(r.Context(), u.ID)
		defer done()
		r = r.WithContext(ctx)
		// Someone who has to set up two-factor does that first.
		if !twoFactorSetupRoutes[r.Pattern] {
			if must, err := s.mustSetUpTwoFactor(r.Context(), u, session); err != nil {
				return err
			} else if must {
				return errTwoFactorRequired
			}
		}
		return h(w, r, u)
	})
}

// access is a user's standing in the organization named by the request path.
type access struct {
	Org       *store.Org
	Role      store.Role
	Namespace string
}

// roleIn resolves a user's role in an organization. Instance admins act as
// owner everywhere.
func (s *Server) roleIn(ctx context.Context, u *store.User, org *store.Org) (store.Role, error) {
	role, err := s.Store.RoleIn(ctx, org.ID, u.ID)
	if errors.Is(err, store.ErrNotFound) {
		if u.IsAdmin {
			return store.RoleOwner, nil
		}
		return "", errNotFound
	}
	return role, err
}

// org loads the organization in the path and checks the user holds at least
// min in it. Non-members get "not found" rather than "forbidden", so the
// existence of an organization is not revealed to outsiders.
func (s *Server) org(r *http.Request, u *store.User, min store.Role) (*access, error) {
	org, err := s.Store.OrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil {
		return nil, err
	}
	role, err := s.roleIn(r.Context(), u, org)
	if err != nil {
		return nil, err
	}
	if !role.AtLeast(min) {
		return nil, errForbidden
	}
	return &access{Org: org, Role: role, Namespace: s.Namespace(org.Slug)}, nil
}

func (s *Server) audit(ctx context.Context, u *store.User, org *store.Org, action, target, detail string) {
	e := store.AuditEntry{Action: action, Target: target, Detail: detail}
	// Without anyone, the panel did it itself.
	if u != nil {
		e.UserID = u.ID
	}
	if org != nil {
		e.OrgID = org.ID
	}
	if err := s.Store.Audit(context.WithoutCancel(ctx), e); err != nil {
		s.Log.Error("writing audit entry", "action", action, "error", err)
		return
	}
	// Pages that show what was done to the server look again.
	if org != nil && target != "" && isActivity(action) {
		s.Events.Publish(Event{Type: "activity", Namespace: s.Namespace(org.Slug), Data: map[string]string{"org": org.Slug, "server": target}})
	}
}

// Handler builds the HTTP handler for the whole panel.
func (s *Server) Handler() http.Handler {
	s.catalog = newCatalog(s.Config.Version)
	if s.Upstream != nil {
		s.catalog.http.Transport = s.Upstream
	}
	s.offsite.since()
	s.workspaces = newWorkspacePool(s.Gateway)
	s.lookNow = make(chan struct{}, 1)

	mux := http.NewServeMux()
	api := func(pattern string, h http.Handler) {
		method, path, _ := strings.Cut(pattern, " ")
		mux.Handle(method+" /api/v1"+path, h)
		s.routes = append(s.routes, pattern)
	}

	api("GET /meta", s.public(s.getMeta))
	api("POST /auth/register", s.public(s.register))
	api("POST /auth/login", s.public(s.login))
	api("POST /auth/logout", s.public(s.logout))
	api("GET /auth/{provider}/start", s.public(s.oauthStart))
	api("GET /auth/{provider}/callback", s.public(s.oauthCallback))
	api("POST /auth/login/code", s.public(s.signInCode))
	api("GET /reset-links/{token}", s.public(s.getResetLink))
	api("POST /reset-links/{token}", s.public(s.useResetLink))

	api("GET /me", s.authed(s.getMe))
	api("GET /nodes", s.authed(s.listNodes))
	api("GET /nodes/usage", s.authed(s.getNodesUsage))
	api("GET /usage", s.authed(s.getUsageSummary))
	api("PATCH /nodes/{node}", s.authed(s.setNode))
	api("POST /nodes/measure", s.authed(s.measureNodes))
	api("GET /panel", s.authed(s.getPanel))
	api("PATCH /panel", s.authed(s.setPanel))
	api("POST /panel/update", s.authed(s.updatePanel))
	api("GET /storage-classes", s.authed(s.listStorageClasses))
	api("PATCH /me", s.authed(s.updateMe))
	api("PATCH /me/look", s.authed(s.setLook))
	api("POST /me/password", s.authed(s.setPassword))
	api("PUT /me/minecraft", s.authed(s.setMinecraftAccount))
	api("DELETE /me/minecraft", s.authed(s.clearMinecraftAccount))
	api("POST /me/minecraft-accounts", s.authed(s.addMinecraftAccount))
	api("DELETE /me/minecraft-accounts/{uuid}", s.authed(s.removeMinecraftAccount))
	api("POST /me/minecraft-accounts/{uuid}/main", s.authed(s.mainMinecraftAccount))
	api("POST /me/minecraft-accounts/{uuid}/verify", s.authed(s.verifyMinecraftAccount))
	api("PUT /me/avatar", s.authed(s.putAvatar))
	api("DELETE /me/avatar", s.authed(s.deleteAvatar))
	api("GET /users/{user}/avatar", s.authed(s.getAvatar))
	api("GET /me/ssh-keys", s.authed(s.listSSHKeys))
	api("POST /me/ssh-keys", s.authed(s.addSSHKey))
	api("POST /me/ssh-keys/import", s.authed(s.importSSHKeys))
	api("DELETE /me/ssh-keys/{id}", s.authed(s.deleteSSHKey))

	api("GET /me/sessions", s.authed(s.listSessions))
	api("DELETE /me/sessions", s.authed(s.endOtherSessions))
	api("DELETE /me/sessions/{id}", s.authed(s.endSession))
	api("POST /me/two-factor/setup", s.authed(s.setUpTwoFactor))
	api("POST /me/two-factor", s.authed(s.enableTwoFactor))
	api("POST /me/two-factor/off", s.authed(s.disableTwoFactor))
	api("POST /me/two-factor/recovery-codes", s.authed(s.newRecoveryCodes))
	api("PUT /settings/two-factor", s.authed(s.putTwoFactorLevel))
	api("POST /users/{user}/reset-link", s.authed(s.createResetLink))
	api("GET /users", s.authed(s.listUsers))
	api("DELETE /users/{user}", s.authed(s.deleteUser))
	api("DELETE /me", s.authed(s.deleteMe))

	api("GET /me/tokens", s.authed(s.listAPITokens))
	api("POST /me/tokens", s.authed(s.createAPIToken))
	api("DELETE /me/tokens/{id}", s.authed(s.deleteAPIToken))

	api("GET /invites/{token}", s.public(s.previewInvite))
	api("POST /invites/{token}/accept", s.authed(s.acceptInvite))

	api("POST /orgs", s.authed(s.createOrg))
	api("GET /orgs/{org}", s.authed(s.getOrg))
	api("PATCH /orgs/{org}", s.authed(s.updateOrg))
	api("DELETE /orgs/{org}", s.authed(s.deleteOrg))
	api("GET /orgs/{org}/members", s.authed(s.listMembers))
	api("PATCH /orgs/{org}/members/{user}", s.authed(s.updateMember))
	api("DELETE /orgs/{org}/members/{user}", s.authed(s.removeMember))
	api("GET /orgs/{org}/invites", s.authed(s.listInvites))
	api("POST /orgs/{org}/invites", s.authed(s.createInvite))
	api("DELETE /orgs/{org}/invites/{token}", s.authed(s.deleteInvite))

	api("GET /orgs/{org}/backup-policy", s.authed(s.getBackupPolicy))
	api("PUT /orgs/{org}/backup-policy", s.authed(s.putBackupPolicy))
	api("POST /orgs/{org}/backup-policy/run", s.authed(s.runBackupPolicy))
	api("GET /orgs/{org}/server-defaults", s.authed(s.getServerDefaults))
	api("PUT /orgs/{org}/server-defaults", s.authed(s.putServerDefaults))
	api("GET /orgs/{org}/icon", s.authed(s.getOrgIcon))
	api("PUT /orgs/{org}/icon", s.authed(s.putOrgIcon))
	api("DELETE /orgs/{org}/icon", s.authed(s.deleteOrgIcon))
	api("GET /orgs/{org}/offsite", s.authed(s.getOffsite))
	api("POST /orgs/{org}/offsite/run", s.authed(s.runOffsite))
	api("GET /orgs/{org}/offsite/snapshots", s.authed(s.offsiteSnapshots))
	api("POST /orgs/{org}/offsite/fetch", s.authed(s.fetchOffsite))
	api("GET /orgs/{org}/snapshots", s.authed(s.listOrgSnapshots))
	api("GET /orgs/{org}/snapshots/{id}", s.authed(s.getSnapshot))
	api("GET /orgs/{org}/snapshots/{id}/icon", s.authed(s.getSnapshotIcon))
	api("GET /orgs/{org}/snapshots/{id}/worlds", s.authed(s.listSnapshotWorlds))
	api("DELETE /orgs/{org}/snapshots", s.authed(s.deleteSnapshots))
	api("PATCH /orgs/{org}/snapshots/{id}", s.authed(s.nameSnapshot))
	api("DELETE /orgs/{org}/snapshots/{id}", s.authed(s.deleteSnapshot))
	api("GET /orgs/{org}/bin", s.authed(s.listBin))
	api("POST /orgs/{org}/bin/{id}/put-back", s.authed(s.putBackSnapshot))
	api("DELETE /orgs/{org}/bin/{id}", s.authed(s.emptyBinSnapshot))
	api("DELETE /orgs/{org}/bin", s.authed(s.emptyBinAll))

	api("GET /orgs/{org}/groups", s.authed(s.listGroups))
	api("POST /orgs/{org}/groups", s.authed(s.createGroup))
	api("PATCH /orgs/{org}/groups/{group}", s.authed(s.updateGroup))
	api("DELETE /orgs/{org}/groups/{group}", s.authed(s.deleteGroup))
	api("GET /orgs/{org}/domains", s.authed(s.getDomains))
	api("PUT /orgs/{org}/domains", s.authed(s.putDomains))
	api("GET /orgs/{org}/servers", s.authed(s.listServers))
	api("POST /orgs/{org}/servers", s.authed(s.createServer))
	api("GET /orgs/{org}/servers/{server}", s.authed(s.getServer))
	api("PATCH /orgs/{org}/servers/{server}", s.authed(s.updateServer))
	api("DELETE /orgs/{org}/servers/{server}", s.authed(s.deleteServer))
	api("POST /orgs/{org}/servers/{server}/{action}", s.authed(s.serverAction))
	api("POST /orgs/{org}/servers/{server}/discard", s.authed(s.discardPending))
	api("POST /orgs/{org}/servers/{server}/archive", s.authed(s.archiveServer))
	api("POST /orgs/{org}/servers/{server}/unarchive", s.authed(s.unarchiveServer))
	api("PUT /orgs/{org}/servers/{server}/content", s.authed(s.uploadContent))
	api("POST /orgs/{org}/content/ids", s.authed(s.contentIDs))
	api("PUT /orgs/{org}/servers/{server}/modpack", s.authed(s.putModpack))
	api("GET /orgs/{org}/servers/{server}/modpack/contents", s.authed(s.getModpackContents))
	api("POST /orgs/{org}/servers/{server}/content/look", s.authed(s.lookAtFound))
	api("DELETE /orgs/{org}/servers/{server}/content/found", s.authed(s.removeFound))
	api("GET /orgs/{org}/servers/{server}/content/icon", s.authed(s.getContentIcon))
	api("GET /orgs/{org}/servers/{server}/modpack/icon", s.authed(s.getModpackIcon))
	api("GET /orgs/{org}/templates", s.authed(s.listTemplates))
	api("POST /orgs/{org}/templates", s.authed(s.createTemplate))
	api("GET /orgs/{org}/templates/{template}", s.authed(s.getTemplate))
	api("PATCH /orgs/{org}/templates/{template}", s.authed(s.updateTemplate))
	api("DELETE /orgs/{org}/templates/{template}", s.authed(s.deleteTemplate))
	api("POST /orgs/{org}/templates/{template}/versions", s.authed(s.addTemplateVersion))
	api("PUT /orgs/{org}/templates/{template}/world", s.authed(s.putTemplateWorld))
	api("DELETE /orgs/{org}/templates/{template}/world", s.authed(s.deleteTemplateWorld))
	api("PATCH /orgs/{org}/templates/{template}/world", s.authed(s.patchTemplateWorld))
	api("DELETE /orgs/{org}/templates/{template}/versions/{id}", s.authed(s.deleteTemplateVersion))
	api("GET /orgs/{org}/uploads", s.authed(s.stagedReceived))
	api("PUT /orgs/{org}/uploads", s.authed(s.stagePart))
	api("DELETE /orgs/{org}/uploads", s.authed(s.discardStaged))
	api("GET /orgs/{org}/player-lists", s.authed(s.listPlayerLists))
	api("POST /orgs/{org}/player-lists", s.authed(s.createPlayerList))
	api("GET /orgs/{org}/player-lists/{list}", s.authed(s.getPlayerList))
	api("PATCH /orgs/{org}/player-lists/{list}", s.authed(s.updatePlayerList))
	api("DELETE /orgs/{org}/player-lists/{list}", s.authed(s.deletePlayerList))
	api("POST /orgs/{org}/player-lists/{list}/players", s.authed(s.addListPlayers))
	api("DELETE /orgs/{org}/player-lists/{list}/players/{uuid}", s.authed(s.removeListPlayer))
	api("GET /orgs/{org}/known-players", s.authed(s.listKnownPlayers))
	api("GET /orgs/{org}/known-players/{name}", s.authed(s.checkPlayerName))
	api("GET /players/{uuid}/head", s.authed(s.getPlayerHead))
	api("GET /orgs/{org}/worlds", s.authed(s.listWorlds))
	api("POST /orgs/{org}/worlds", s.authed(s.saveWorld))
	api("POST /orgs/{org}/worlds/upload", s.authed(s.uploadWorld))
	api("GET /orgs/{org}/worlds/{world}", s.authed(s.getWorld))
	api("PATCH /orgs/{org}/worlds/{world}", s.authed(s.updateWorld))
	api("DELETE /orgs/{org}/worlds/{world}", s.authed(s.deleteWorld))
	api("GET /orgs/{org}/worlds/{world}/archive", s.authed(s.downloadWorld))
	api("GET /orgs/{org}/worlds/{world}/icon", s.authed(s.getWorldIcon))
	api("PUT /orgs/{org}/worlds/{world}/icon", s.authed(s.putWorldIcon))
	api("PUT /orgs/{org}/worlds/{world}/resource-pack", s.authed(s.putWorldPack))
	api("DELETE /orgs/{org}/worlds/{world}/icon", s.authed(s.deleteWorldIcon))
	api("GET /orgs/{org}/worlds/{world}/datapacks", s.authed(s.getWorldDatapacks))
	api("GET /orgs/{org}/worlds/{world}/datapacks/icon", s.authed(s.getWorldDatapackIcon))
	api("PUT /orgs/{org}/servers/{server}/import", s.authed(s.importFiles))
	api("GET /orgs/{org}/servers/{server}/import/upload", s.authed(s.importUploaded))
	api("PUT /orgs/{org}/servers/{server}/import/upload", s.authed(s.importUploadPart))
	api("DELETE /orgs/{org}/servers/{server}/import/upload", s.authed(s.importDiscardUpload))
	api("GET /orgs/{org}/servers/{server}/world", s.authed(s.getServerWorld))
	api("GET /orgs/{org}/servers/{server}/world/archive", s.authed(s.downloadServerWorld))
	api("GET /orgs/{org}/servers/{server}/worlds", s.authed(s.listServerWorlds))
	api("GET /orgs/{org}/servers/{server}/activity", s.authed(s.serverActivity))
	api("GET /orgs/{org}/servers/{server}/lists", s.authed(s.getGameLists))
	api("DELETE /orgs/{org}/servers/{server}/lists/{list}/{name}", s.authed(s.removeFromGameList))
	api("GET /orgs/{org}/servers/{server}/console", s.authed(s.streamConsole))
	api("POST /orgs/{org}/servers/{server}/console", s.authed(s.runCommand))
	api("GET /orgs/{org}/servers/{server}/console/commands", s.authed(s.getCommands))
	api("GET /orgs/{org}/servers/{server}/logs", s.authed(s.listLogs))
	api("GET /orgs/{org}/servers/{server}/logs/file", s.authed(s.readLogFile))
	api("GET /orgs/{org}/servers/{server}/snapshots", s.authed(s.listServerSnapshots))
	api("POST /orgs/{org}/servers/{server}/snapshots", s.authed(s.createSnapshot))
	api("POST /orgs/{org}/servers/{server}/snapshots/{id}/restore", s.authed(s.restoreSnapshot))
	api("GET /orgs/{org}/servers/{server}/operation", s.authed(s.getOperation))
	api("GET /orgs/{org}/servers/{server}/usage", s.authed(s.getUsage))
	api("GET /orgs/{org}/servers/{server}/placement", s.authed(s.getPlacement))
	api("POST /orgs/{org}/servers/{server}/move", s.authed(s.moveServer))
	api("GET /orgs/{org}/servers/{server}/terminal", s.authed(s.terminal))
	api("GET /orgs/{org}/servers/{server}/icon", s.authed(s.getServerIcon))
	api("PUT /orgs/{org}/servers/{server}/icon", s.authed(s.putServerIcon))
	api("DELETE /orgs/{org}/servers/{server}/icon", s.authed(s.deleteServerIcon))
	api("PUT /orgs/{org}/servers/{server}/resource-pack", s.authed(s.putResourcePack))
	api("DELETE /orgs/{org}/servers/{server}/resource-pack", s.authed(s.deleteResourcePack))
	// Several packs joined into one, in order.
	api("POST /orgs/{org}/servers/{server}/resource-packs", s.authed(s.addToStack))
	api("POST /orgs/{org}/servers/{server}/resource-packs/url", s.authed(s.addURLToStack))
	api("PUT /orgs/{org}/servers/{server}/resource-packs", s.authed(s.orderStack))
	api("GET /orgs/{org}/servers/{server}/files", s.authed(s.listFiles))
	api("DELETE /orgs/{org}/servers/{server}/files", s.authed(s.deleteFile))
	api("GET /orgs/{org}/servers/{server}/files/content", s.authed(s.readFile))
	api("PUT /orgs/{org}/servers/{server}/files/content", s.authed(s.writeFile))
	api("GET /orgs/{org}/servers/{server}/files/upload", s.authed(s.fileReceived))
	api("DELETE /orgs/{org}/servers/{server}/files/upload", s.authed(s.discardFileParts))
	api("POST /orgs/{org}/servers/{server}/files/mkdir", s.authed(s.makeDir))
	api("POST /orgs/{org}/servers/{server}/files/rename", s.authed(s.renameFile))
	api("POST /orgs/{org}/servers/{server}/files/extract", s.authed(s.extractArchive))
	api("GET /orgs/{org}/servers/{server}/files/archive", s.authed(s.downloadFolder))
	api("GET /orgs/{org}/servers/{server}/files/search", s.authed(s.searchFiles))

	api("GET /events", s.authed(s.streamEvents))
	api("GET /orgs/{org}/presence", s.authed(s.getPresence))
	api("PUT /orgs/{org}/presence", s.authed(s.putPresence))

	api("GET /catalog/minecraft/versions", s.authed(s.minecraftVersions))
	api("GET /catalog/minecraft/pack-formats", s.authed(s.packFormats))
	api("GET /catalog/modrinth/search", s.authed(s.modrinthSearch))
	api("GET /catalog/modrinth/categories", s.authed(s.modrinthCategories))
	api("GET /catalog/modrinth/projects", s.authed(s.modrinthProjects))
	api("GET /catalog/modrinth/projects/{id}/versions", s.authed(s.modrinthVersions))
	api("POST /catalog/sha1", s.authed(s.hashURL))
	api("POST /catalog/modrinth/files", s.authed(s.modrinthFiles))
	api("GET /catalog/curseforge/search", s.authed(s.curseForgeSearch))
	api("GET /catalog/curseforge/categories", s.authed(s.curseForgeCategoryList))
	api("GET /catalog/curseforge/projects", s.authed(s.curseForgeProjects))
	api("GET /catalog/curseforge/projects/{id}/versions", s.authed(s.curseForgeVersions))
	api("GET /catalog/curseforge/projects/{id}/page", s.authed(s.curseForgePage))

	// Uploaded resource packs, fetched by players' games with no session.
	mux.Handle("/packs/", s.PackHandler())
	mux.Handle("/api/", s.public(func(http.ResponseWriter, *http.Request) error { return errNotFound }))
	if s.Static != nil {
		mux.Handle("/", s.staticHandler())
	}
	return timed(stallLimits(mux))
}

// staticHandler serves the web UI, falling back to index.html so that
// client-side routes load on a hard refresh.
func (s *Server) staticHandler() http.Handler {
	files := http.FileServerFS(s.Static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path == "" {
			path = "index.html"
		}
		if _, err := fs.Stat(s.Static, path); err != nil {
			// A script or stylesheet that is not there belongs to another
			// build. The page is no answer to that: a browser asking for a
			// script would be handed HTML and told all was well.
			if strings.HasPrefix(path, "assets/") {
				// Not to be kept either: WebKit holds on to a 404 for a
				// script and answers the next request for it from memory.
				w.Header().Set("Cache-Control", "no-store")
				http.NotFound(w, r)
				return
			}
			path = "index.html"
		}
		if strings.HasPrefix(path, "assets/") {
			// Build output under assets/ is content-hashed.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if path == "index.html" {
			// No other site may show the panel in a frame of its own, to
			// have people click in it unknowing; and a link out of the
			// panel does not take the address of the page it was on,
			// which may hold a reset link or an invite.
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
			w.Header().Set("Referrer-Policy", "same-origin")
			// Written directly: the file server would redirect any request
			// for index.html back to its directory.
			page, err := fs.ReadFile(s.Static, "index.html")
			if err != nil {
				http.Error(w, "The web UI is not built.", http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(page)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/" + path
		files.ServeHTTP(w, r2)
	})
}

const sessionTTL = 30 * 24 * time.Hour

// providerCallback is the route a sign-in through a provider ends on.
const providerCallback = "GET /api/v1/auth/{provider}/callback"

// startSession signs a browser in. The session is of a sign-in through a
// provider if it is made on the provider's callback, and of a password
// otherwise, as at sign-up: see openSession.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID string) error {
	method := store.SignedInWithPassword
	if r.Pattern == providerCallback {
		method = store.SignedInWithProvider
	}
	return s.openSession(w, r, userID, method)
}

// openSession signs a browser in as a user, by method: one of the
// store.SignedInWith values.
func (s *Server) openSession(w http.ResponseWriter, r *http.Request, userID, method string) error {
	token, err := s.Store.OpenSession(r.Context(), userID, sessionTTL, s.sessionInfo(r, method))
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/",
		MaxAge: int(sessionTTL.Seconds()), HttpOnly: true, Secure: s.secureCookies(), SameSite: http.SameSiteLaxMode,
	})
	return nil
}
