package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/backup"
	"github.com/GT-Drehmal/avSYS/internal/controller"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// operation is a snapshot or restore under way on one server. There is at
// most one per server at a time.
type operation struct {
	Kind   string `json:"kind"`
	Org    string `json:"org"`
	Server string `json:"server"`
	// Snapshot is the one being restored to, for a restore.
	Snapshot  string    `json:"snapshot,omitempty"`
	Stage     string    `json:"stage"`
	Percent   float64   `json:"percent"`
	StartedAt time.Time `json:"startedAt"`
	// stop calls the operation off, for the kinds that can be.
	stop context.CancelFunc
}

const (
	kindSnapshot = "snapshot"
	kindRestore  = "restore"
	// kindCreate is a new server receiving its files from a snapshot.
	kindCreate = "create"
	// kindDeleteServer is a server being snapshotted one last time and then
	// deleted.
	kindDeleteServer = "delete-server"
)

// rewrites reports whether an operation of this kind replaces the server's
// files, so that nothing else may touch the server while it runs.
//
// A server on its way to being deleted counts: nothing is rewritten, but a
// change made after its last snapshot would be lost with it. So does one
// being moved, whose files are put back on another node.
func rewrites(kind string) bool {
	return kind == kindRestore || kind == kindCreate || kind == kindDeleteServer || kind == kindMove || kind == kindImport || kind == kindArchive || kind == kindUnarchive
}

// operations decides who may touch a server or a snapshot at a time. One
// lock covers every question it answers, so that "nothing is running, so I
// may" and "now something is running" cannot both be true.
type operations struct {
	mu      sync.Mutex
	running map[string]*operation
	// changes counts requests that are in the middle of changing a server.
	changes map[string]int
	// deleting holds snapshots that are being removed, by namespace and ID.
	deleting map[string]bool
}

func (o *operations) init() {
	if o.running == nil {
		o.running, o.changes, o.deleting = map[string]*operation{}, map[string]int{}, map[string]bool{}
	}
}

// begin claims a server for an operation. ok is false if it already has one,
// if a change to it is still being applied, or if the snapshot it needs is
// being deleted.
func (o *operations) begin(namespace, org, server, kind, snapshot string) (*operation, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.init()
	key := namespace + "/" + server
	if o.running[key] != nil || o.changes[key] > 0 || (snapshot != "" && o.deleting[namespace+"/"+snapshot]) {
		return nil, false
	}
	op := &operation{Kind: kind, Org: org, Server: server, Snapshot: snapshot, Stage: "Starting", StartedAt: time.Now().UTC()}
	o.running[key] = op
	return op, true
}

func (o *operations) end(namespace, server string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.running, namespace+"/"+server)
}

// stoppable gives an operation the means to be called off.
func (o *operations) stoppable(op *operation, stop context.CancelFunc) {
	o.mu.Lock()
	defer o.mu.Unlock()
	op.stop = stop
}

// callOff stops the operation running on a server if it is of the given kind
// and can be stopped. The operation still has to wind down: it is over when
// current no longer returns it.
func (o *operations) callOff(namespace, server, kind string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	op := o.running[namespace+"/"+server]
	if op == nil || op.Kind != kind || op.stop == nil {
		return false
	}
	op.stop()
	return true
}

// change admits a request that is about to change a server, unless an
// operation of one of the given kinds owns it. The caller must call release
// when the change has been made; until then no operation can start.
func (o *operations) change(namespace, server string, blockedBy ...string) (release func(), blocker *operation) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.init()
	key := namespace + "/" + server
	if op := o.running[key]; op != nil && slices.Contains(blockedBy, op.Kind) {
		copied := *op
		return nil, &copied
	}
	o.changes[key]++
	return func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		if o.changes[key]--; o.changes[key] <= 0 {
			delete(o.changes, key)
		}
	}, nil
}

// remove admits the deletion of a snapshot, unless a restore is using it.
// Until release is called no restore to that snapshot can start.
// heldIn names a server whose files are to be put back from this snapshot,
// as one whose restore or move was cut short says on itself, or "". Such a
// snapshot is all there may be of them.
func (s *Server) heldIn(ctx context.Context, namespace, snapshot string) (string, error) {
	var list avsysv1.MinecraftServerList
	// Not knowing is not taken as free: it may be the only copy of a
	// server's files.
	if err := s.Client.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return "", &Error{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: "Could not check whether this snapshot is in use, so nothing was deleted. Try again."}
	}
	for _, mc := range list.Items {
		if mc.Annotations[avsysv1.AnnotationRestoring] == snapshot {
			return mc.Name, nil
		}
	}
	return "", nil
}

// carry records the snapshot an operation is carrying a server's files in,
// which may not be deleted until it is over. ok is false if it is being
// deleted already.
func (o *operations) carry(namespace string, op *operation, snapshot string) (ok bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.init()
	if o.deleting[namespace+"/"+snapshot] {
		return false
	}
	op.Snapshot = snapshot
	return true
}

func (o *operations) remove(namespace, snapshot string) (release func(), ok bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.init()
	for key, op := range o.running {
		if strings.HasPrefix(key, namespace+"/") && op.Snapshot == snapshot {
			return nil, false
		}
	}
	key := namespace + "/" + snapshot
	if o.deleting[key] {
		return nil, false
	}
	o.deleting[key] = true
	return func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		delete(o.deleting, key)
	}, true
}

// current returns a copy of the operation running on a server, if any.
func (o *operations) current(namespace, server string) *operation {
	o.mu.Lock()
	defer o.mu.Unlock()
	if op := o.running[namespace+"/"+server]; op != nil {
		copied := *op
		return &copied
	}
	return nil
}

// busy is whether an operation runs on a server, or a request is in the
// middle of changing it or holding it still.
func (o *operations) busy(namespace, server string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	key := namespace + "/" + server
	return o.running[key] != nil || o.changes[key] > 0
}

func (o *operations) inNamespace(namespace string) []operation {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := []operation{}
	for key, op := range o.running {
		if strings.HasPrefix(key, namespace+"/") {
			out = append(out, *op)
		}
	}
	return out
}

// set updates an operation's progress and tells open pages about it.
func (s *Server) setOperation(namespace string, op *operation, stage string, percent float64) {
	s.ops.mu.Lock()
	op.Stage, op.Percent = stage, percent
	copied := *op
	s.ops.mu.Unlock()
	s.Events.Publish(Event{Type: "operation.progress", Namespace: namespace, Data: copied})
}

// operationDone is sent when a snapshot or restore ends, either way.
type operationDone struct {
	Kind   string `json:"kind"`
	Org    string `json:"org"`
	Server string `json:"server"`
	Error  string `json:"error,omitempty"`
	// Scheduled is set for the daily snapshots, which nobody asked for just
	// now: how they went shows on the server, not in a toast.
	Scheduled bool `json:"scheduled,omitempty"`
	// CalledOff is set when the operation ended because someone stopped it,
	// which is not a failure anyone needs telling about.
	CalledOff bool             `json:"calledOff,omitempty"`
	Snapshot  *backup.Snapshot `json:"snapshot,omitempty"`
}

var (
	errBusy           = &Error{Status: http.StatusConflict, Code: "busy", Message: "A snapshot or restore is already running on this server."}
	errNoBackups      = &Error{Status: http.StatusServiceUnavailable, Code: "backups_unavailable", Message: "Snapshots are not set up on this panel."}
	errNoSuchSnapshot = &Error{Status: http.StatusNotFound, Code: "not_found", Message: "No such snapshot."}
)

func snapshotError(err error) error {
	switch {
	case errors.Is(err, backup.ErrNotFound):
		return errNoSuchSnapshot
	case errors.Is(err, backup.ErrNotBinned):
		return &Error{Status: http.StatusNotFound, Code: "not_found", Message: "That snapshot is not in Recently deleted."}
	case errors.Is(err, backup.ErrUnavailable):
		return errNoBackups
	}
	return err
}

var (
	errRestoring    = &Error{Status: http.StatusConflict, Code: "restoring", Message: "This server is being restored. Wait for that to finish."}
	errDeleting     = &Error{Status: http.StatusConflict, Code: "deleting", Message: "This server is being deleted."}
	errMoving       = &Error{Status: http.StatusConflict, Code: "moving", Message: "This server is being moved to another node. Wait for that to finish."}
	errCreating     = &Error{Status: http.StatusConflict, Code: "creating", Message: "This server is still being created. Wait for that to finish."}
	errSnapshotting = &Error{Status: http.StatusConflict, Code: "busy", Message: "A snapshot of this server is being taken. Try again when the snapshot has finished."}
	// errRestoreIncomplete is returned to anything that would run the game
	// on files a restore started on and did not finish.
	errRestoreIncomplete = &Error{Status: http.StatusConflict, Code: "restore_incomplete",
		Message: "A restore did not finish, so files may be missing. Restore the snapshot again before starting the server."}
	// errCreateIncomplete is the same for a server that never received all of
	// the files it was to be made from.
	errCreateIncomplete = &Error{Status: http.StatusConflict, Code: "create_incomplete",
		Message: "Creating this server did not finish, so files are missing. Delete the server and create it again."}
)

// changing admits a request that changes a server. While a restore owns the
// server nothing else may touch it: starting the game would run it on a
// half-restored world, and most other changes replace the pod the restore is
// working through. A snapshot, a template's too, only needs the game not to
// be started or restarted under it, which callers ask for with
// alsoDuringSnapshot.
//
// The caller must call release once its change has been made.
func (s *Server) changing(mc *avsysv1.MinecraftServer, alsoDuringSnapshot bool) (release func(), err error) {
	release, err = s.admit(mc, alsoDuringSnapshot)
	if err != nil {
		return nil, err
	}
	// A move cut short holds it as one under way does, until it is finished.
	if err := halfMoved(mc); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// admit is changing without holding off a server whose move did not
// finish, for what such a server may still have done to it: deleting it.
func (s *Server) admit(mc *avsysv1.MinecraftServer, alsoDuringSnapshot bool) (release func(), err error) {
	kinds := []string{kindRestore, kindCreate, kindDeleteServer, kindMove, kindImport, kindArchive, kindUnarchive}
	if alsoDuringSnapshot {
		kinds = append(kinds, kindSnapshot, kindTemplate)
	}
	release, blocker := s.ops.change(mc.Namespace, mc.Name, kinds...)
	if blocker == nil {
		return release, nil
	}
	return nil, heldBy(blocker.Kind)
}

// heldBy is the refusal given while an operation of that kind owns a server.
func heldBy(kind string) error {
	switch kind {
	case kindRestore:
		return errRestoring
	case kindCreate:
		return errCreating
	case kindDeleteServer:
		return errDeleting
	case kindMove:
		return errMoving
	case kindImport:
		return errImporting
	case kindArchive:
		return errArchivingNow
	case kindUnarchive:
		return errUnarchivingNow
	}
	return errSnapshotting
}

// restoreUnfinished reports whether a restore started on this server's files
// and never completed.
func restoreUnfinished(mc *avsysv1.MinecraftServer) bool {
	_, marked := mc.Annotations[avsysv1.AnnotationRestoring]
	return marked
}

// createUnfinished reports whether the server was being made from a snapshot
// and has not received all of its files.
func createUnfinished(mc *avsysv1.MinecraftServer) bool {
	_, marked := mc.Annotations[avsysv1.AnnotationCreating]
	return marked
}

// unfinished is the reason the game may not be run on this server's files, or
// nil when it may.
func unfinished(mc *avsysv1.MinecraftServer) error {
	switch {
	case createUnfinished(mc):
		return errCreateIncomplete
	case restoreUnfinished(mc):
		return errRestoreIncomplete
	case importUnfinished(mc):
		return errImportIncomplete
	case controller.Archived(mc):
		return errArchived
	}
	return nil
}

// settled reports whether a server is in a state its files can be copied in:
// running, where the game can be told to hold its saves, or with no game
// running at all. In between, a game is starting or shutting down and
// writing as it pleases.
func settled(mc *avsysv1.MinecraftServer) error {
	switch mc.Status.Phase {
	case avsysv1.PhaseRunning, avsysv1.PhaseStopped, avsysv1.PhaseSleeping:
		return nil
	}
	state := strings.ToLower(string(mc.Status.Phase))
	if state == "" {
		state = "not ready"
	}
	return &Error{Status: http.StatusConflict, Code: "unsettled", Message: fmt.Sprintf("This server is %s. Wait until the server is running or stopped, then try again.", state)}
}

// snapshotRecord is stored inside every snapshot. It is what lets a server be
// recreated from the repository alone.
//
// It holds nothing that differs from one snapshot to the next unless the
// server did: no time, no panel version. A scheduled snapshot is skipped
// when the files are unchanged, and this is one of the files.
type snapshotRecord struct {
	Format int                         `json:"format"`
	Org    string                      `json:"org"`
	Server string                      `json:"server"`
	Spec   avsysv1.MinecraftServerSpec `json:"spec"`
	// AutoOps is the note of which operators in the files the panel made
	// for their role, as it stood when the snapshot was taken. It goes
	// back on with the files, so that someone who was an operator then and
	// has no claim to it now is taken off again.
	AutoOps string `json:"autoOps,omitempty"`
	// AutoWhitelist is the same for the whitelist.
	AutoWhitelist string `json:"autoWhitelist,omitempty"`
}

// roleListNotes is the record's notes by the annotation each belongs on.
func (r *snapshotRecord) roleListNotes() map[string]string {
	return map[string]string{avsysv1.AnnotationAutoOps: r.AutoOps, avsysv1.AnnotationAutoWhitelist: r.AutoWhitelist}
}

func softwareOf(spec *avsysv1.MinecraftServerSpec) (version, loader string) {
	if spec.Modpack != nil {
		return spec.Modpack.GameVersion, spec.Modpack.Loader
	}
	return spec.Version, string(spec.Loader)
}

type snapshotList struct {
	// Available is false when the panel cannot run restic at all.
	Available  bool           `json:"available"`
	Snapshots  []snapshotView `json:"snapshots"`
	Operations []operation    `json:"operations"`
	// Usage is only measured for the organization-wide list.
	Usage *backup.Usage `json:"usage,omitempty"`
}

// listOrgSnapshots returns every snapshot in the organization's repository,
// including those of servers that no longer exist.
func (s *Server) listOrgSnapshots(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, err := s.org(r, u, store.RoleViewer)
	if err != nil {
		return err
	}
	out := snapshotList{Available: s.Backups.Available(), Snapshots: []snapshotView{}, Operations: s.ops.inNamespace(a.Namespace)}
	if !out.Available {
		writeJSON(w, http.StatusOK, out)
		return nil
	}
	listed := time.Now()
	// The names of those no longer there go. What is held is the whole of
	// it, those in the bin with theirs kept for when they are put back, read
	// with the list: one put in the bin or back meanwhile is in it.
	all, held, err := s.Backups.Inventory(r.Context(), a.Org.Slug)
	if err != nil {
		return err
	}
	s.forgetGoneNames(context.WithoutCancel(r.Context()), a, held, listed)
	// Templates' are on their own page.
	for _, snap := range s.named(r.Context(), a, all) {
		if !isTemplate(&snap.Snapshot) {
			out.Snapshots = append(out.Snapshots, snap)
		}
	}
	usage, err := s.Backups.Usage(r.Context(), a.Org.Slug)
	if err != nil {
		return err
	}
	out.Usage = &usage
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) listServerSnapshots(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, mc, err := s.server(r, u, store.RoleViewer)
	if err != nil {
		return err
	}
	out := snapshotList{Available: s.Backups.Available(), Snapshots: []snapshotView{}, Operations: []operation{}}
	if op := s.ops.current(a.Namespace, mc.Name); op != nil {
		out.Operations = append(out.Operations, *op)
	}
	if out.Available {
		all, err := s.Backups.List(r.Context(), a.Org.Slug)
		if err != nil {
			return err
		}
		var its []backup.Snapshot
		for _, snap := range all {
			if snap.Server == mc.Name && !isTemplate(&snap) {
				its = append(its, snap)
			}
		}
		out.Snapshots = append(out.Snapshots, s.named(r.Context(), a, its)...)
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// createSnapshot takes a snapshot now. It answers as soon as the snapshot has
// started; with ?wait=true it answers when it is done, with the snapshot.
func (s *Server) createSnapshot(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, mc, err := s.server(r, u, store.RoleOperator)
	if err != nil {
		return err
	}
	if !s.Backups.Available() {
		return errNoBackups
	}
	// What an interrupted restore left behind is not something to keep as if
	// it were a state of the server. Only another restore gets it out of that.
	if err := unfinished(mc); err != nil {
		return err
	}
	if err := settled(mc); err != nil {
		return err
	}
	op, ok := s.ops.begin(a.Namespace, a.Org.Slug, mc.Name, kindSnapshot, "")
	if !ok {
		return errBusy
	}
	// What the caller is told has started is a copy: the original is updated
	// by the work as it goes.
	started := *op
	work := func(ctx context.Context) (*backup.Snapshot, error) {
		ctx, cancel := context.WithTimeout(ctx, operationTimeout)
		defer cancel()
		snap, err := s.takeSnapshot(ctx, a.Org.Slug, mc, op, backup.TriggerManual, u.Username)
		s.finishOperation(ctx, a.Namespace, mc.Name, kindSnapshot, snap, snap, err)
		if err == nil {
			s.audit(ctx, u, a.Org, "snapshot.create", mc.Name, snap.ID)
		}
		return snap, err
	}
	if r.URL.Query().Get("wait") == "true" {
		// The caller hanging up does not stop the work, but the work still
		// has a limit of its own.
		snap, err := work(context.WithoutCancel(r.Context()))
		if err != nil {
			return operationFailed(err)
		}
		writeJSON(w, http.StatusCreated, snap)
		return nil
	}
	go func() { _, _ = work(context.Background()) }()
	writeJSON(w, http.StatusAccepted, started)
	return nil
}

const operationTimeout = 6 * time.Hour

func operationFailed(err error) error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	if errors.Is(err, backup.ErrOldWorkspace) {
		return &Error{Status: http.StatusConflict, Code: "workspace_outdated", Message: "Restart the server, then try again."}
	}
	return &Error{Status: http.StatusBadGateway, Code: "snapshot_failed", Message: sentence(plainly(err))}
}

// failure is an error with a plain account of what went wrong, for people,
// and the error underneath, for the log.
type failure struct {
	plain string
	err   error
}

func (f *failure) Error() string { return f.plain + ": " + f.err.Error() }
func (f *failure) Unwrap() error { return f.err }

func failed(err error, format string, args ...any) error {
	return &failure{plain: fmt.Sprintf(format, args...), err: err}
}

// saidPlainly are errors whose own words are fit to show.
var saidPlainly = []error{
	backup.ErrNotFound, backup.ErrUnavailable, backup.ErrIncomplete, backup.ErrUnchanged,
	backup.ErrOldWorkspace, backup.ErrRejectedLeft, backup.ErrNoOffsite, backup.ErrNotEmpty,
}

// plainly is what to tell people of an operation that failed: the plain
// accounts along err's chain, without the connection errors, commands and
// addresses underneath. Those go to the log.
func plainly(err error) string {
	var parts []string
	for e := err; e != nil; e = errors.Unwrap(e) {
		if f, ok := e.(*failure); ok {
			parts = append(parts, f.plain)
			continue
		}
		if a, ok := e.(*Error); ok {
			parts = append(parts, a.Message)
			break
		}
		if slices.Contains(saidPlainly, e) {
			parts = append(parts, e.Error())
			break
		}
		if e == context.DeadlineExceeded {
			parts = append(parts, "it took too long")
			break
		}
	}
	if len(parts) == 0 {
		return "something went wrong; the panel's log has the details"
	}
	for i := 1; i < len(parts); i++ {
		parts[i] = strings.TrimSuffix(lowerFirst(parts[i]), ".")
	}
	return strings.Join(parts, ": ")
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// sentence makes a plain account into one to show on its own.
func sentence(s string) string {
	if s == "" {
		return s
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(s, ".") && !strings.HasSuffix(s, ")") {
		s += "."
	}
	return s
}

// takeSnapshot saves the server as it is now. A running game is told to
// write everything out and then hold its saves until the files are copied.
func (s *Server) takeSnapshot(ctx context.Context, org string, mc *avsysv1.MinecraftServer, op *operation, trigger, by string) (*backup.Snapshot, error) {
	return s.takeSnapshotAs(ctx, org, mc, op, trigger, by, mc.Name)
}

// takeSnapshotAs is takeSnapshot, the snapshot taken under host rather than
// the server's name: as a template's, which is not part of its history.
func (s *Server) takeSnapshotAs(ctx context.Context, org string, mc *avsysv1.MinecraftServer, op *operation, trigger, by, host string) (*backup.Snapshot, error) {
	return s.takeSnapshotWith(ctx, org, mc, op, trigger, by, host, false)
}

// snapshotKind says whether a snapshot is taken whole, with the workspace's
// home, and whether it is skipped when nothing changed since the last one.
// One that carries a server to another node, or that is all there will be
// of its files once its volume is gone, is whole: it is always taken, as
// the last one does not have the home.
func snapshotKind(trigger string, whole bool) (wholeOut, skipUnchanged bool) {
	if whole || trigger == backup.TriggerMove {
		return true, false
	}
	// A scheduled snapshot of a server nothing has happened to is not
	// taken, and neither is a final one or one to copy from: the last one is
	// as good.
	return false, trigger == backup.TriggerScheduled || trigger == backup.TriggerFinal || trigger == backup.TriggerCopy || trigger == backup.TriggerArchive
}

// takeSnapshotWith is takeSnapshotAs, the snapshot taken whole where whole
// is set: see snapshotKind.
func (s *Server) takeSnapshotWith(ctx context.Context, org string, mc *avsysv1.MinecraftServer, op *operation, trigger, by, host string, whole bool) (*backup.Snapshot, error) {
	// The caller read the server before it held the claim, and it may have
	// been started, stopped or changed since. From here it cannot be.
	mc, err := s.fresh(ctx, mc)
	if err != nil {
		return nil, err
	}
	if err := settled(mc); err != nil {
		return nil, err
	}
	ws, err := s.Gateway.DialWorkspace(ctx, mc.Namespace, mc.Name)
	if err != nil {
		return nil, failed(err, "the server's files are not reachable")
	}
	defer ws.Close()

	if mc.Status.Phase == avsysv1.PhaseRunning {
		s.setOperation(mc.Namespace, op, "Saving the world", 0)
		// Without the game's saves held the copy could miss what the game
		// still holds in memory, or catch a file half written. That is not a
		// snapshot anyone should restore from, so there is none.
		release, told, err := s.holdSaves(ctx, mc, ws)
		switch {
		case err != nil && !told:
			return nil, failed(err, "the game did not answer, so the world could not be saved first (stop the server to snapshot the files as they are)")
		case err != nil:
			return nil, failed(err, "the game did not finish writing the world out")
		}
		defer release()
	}

	// The game restarting while its files are copied, on its own or because
	// someone restarted it, would leave a copy that mixes two states. Its
	// container is looked at before and after to tell.
	before := s.gameInstance(ctx, mc)

	version, loader := softwareOf(&mc.Spec)
	// When the server is snapshotted is not part of what it was: changing
	// that alone should not count as the server having changed.
	recorded := *mc.Spec.DeepCopy()
	recorded.Backups = nil
	meta := backup.Meta{
		Server: host, Trigger: trigger, By: by, Version: version, Loader: loader,
		Record: snapshotRecord{Format: 1, Org: org, Server: mc.Name, Spec: recorded, AutoOps: mc.Annotations[avsysv1.AnnotationAutoOps], AutoWhitelist: mc.Annotations[avsysv1.AnnotationAutoWhitelist]},
	}
	meta.Whole, meta.SkipUnchanged = snapshotKind(trigger, whole)
	s.setOperation(mc.Namespace, op, "Copying files", 0)
	last := time.Time{}
	snap, err := s.Backups.Snapshot(ctx, org, ws, meta, func(p backup.Progress) {
		// restic reports many times a second; pages do not need that.
		if time.Since(last) < 500*time.Millisecond {
			return
		}
		last = time.Now()
		s.setOperation(mc.Namespace, op, "Copying files", p.Percent)
	})
	if err != nil {
		if errors.Is(err, io.EOF) || strings.Contains(err.Error(), "EOF") || strings.Contains(err.Error(), "closed") {
			return nil, failed(err, "the connection to the server's files was lost while they were being copied, which is what happens when the server is stopped or started meanwhile; no snapshot was kept")
		}
		return nil, err
	}
	if after := s.gameInstance(ctx, mc); after != before {
		// The copy cannot be trusted and must not be offered for a restore.
		if err := s.Backups.Delete(context.WithoutCancel(ctx), org, snap.ID); err != nil {
			s.Log.Error("could not remove a snapshot taken across a restart of the game", "server", mc.Name, "snapshot", snap.ID, "error", err)
		}
		return nil, errors.New("the game restarted while its files were being copied, so the snapshot was discarded; take it again")
	}
	return snap, nil
}

// fresh returns the server as it is now.
func (s *Server) fresh(ctx context.Context, mc *avsysv1.MinecraftServer) (*avsysv1.MinecraftServer, error) {
	now := &avsysv1.MinecraftServer{}
	if err := s.Client.Get(ctx, client.ObjectKeyFromObject(mc), now); err != nil {
		return nil, err
	}
	return now, nil
}

// gameInstance identifies the running instance of a server's game container:
// it changes whenever that container is restarted or its pod replaced. It is
// empty for a server with no game running.
func (s *Server) gameInstance(ctx context.Context, mc *avsysv1.MinecraftServer) string {
	pod := &corev1.Pod{}
	if err := s.Client.Get(ctx, client.ObjectKey{Namespace: mc.Namespace, Name: mc.Name}, pod); err != nil {
		return ""
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name == controller.MinecraftContainer {
			return fmt.Sprintf("%s/%d/%s", pod.UID, cs.RestartCount, cs.ContainerID)
		}
	}
	return string(pod.UID)
}

// markRestoring notes on a server that a restore to the given snapshot is
// rewriting its files, or with an empty ID that it no longer is.
func (s *Server) markRestoring(ctx context.Context, key client.ObjectKey, snapshot string) error {
	mc := &avsysv1.MinecraftServer{}
	if err := s.Client.Get(ctx, key, mc); err != nil {
		return err
	}
	orig := mc.DeepCopy()
	if snapshot == "" {
		delete(mc.Annotations, avsysv1.AnnotationRestoring)
		// So is an import that did not finish, such as a world replaced
		// part of the way: the snapshot's files are whole.
		delete(mc.Annotations, avsysv1.AnnotationImporting)
		// A move left to be finished by a restore is finished by it.
		delete(mc.Annotations, avsysv1.AnnotationMoving)
		delete(mc.Annotations, avsysv1.AnnotationMoveWas)
		// Its folders may hold other content now.
		defer s.lookSoon(key.Namespace, key.Name)
	} else {
		if mc.Annotations == nil {
			mc.Annotations = map[string]string{}
		}
		mc.Annotations[avsysv1.AnnotationRestoring] = snapshot
	}
	return s.Client.Patch(ctx, mc, client.MergeFrom(orig))
}

// savingPausedMark is the file in a server's workspace that is there while a
// snapshot holds the game's saves. The mc helper there will not send the
// game's commands for saving while it is.
const savingPausedMark = "/tmp/avsys/saving-paused"

// runIn runs a fixed command in a workspace and waits for it.
func runIn(ws *ssh.Client, command string) error {
	session, err := backup.CommandSession(ws)
	if err != nil {
		return err
	}
	defer session.Close()
	return session.Run(command)
}

// holdSaves tells a running game to write everything out and then hold its
// saves, so that its world's files can be copied whole: save-off, then
// save-all flush. release lets it save again, whatever happened meanwhile,
// the request that asked for it abandoned included. told is whether the game
// took save-off. With err nothing is held: saving has been switched back on,
// as far as the game answers.
//
// It is noted on the server before the game is told, so that a panel which
// dies meanwhile leaves word for the one that replaces it (ResumeSaving): a
// game left with saving off loses everything at its next stop. It is said in
// the workspace too, where the mc helper turns away the game's commands for
// saving while it lasts.
func (s *Server) holdSaves(ctx context.Context, mc *avsysv1.MinecraftServer, ws *ssh.Client) (release func(), told bool, err error) {
	key := client.ObjectKeyFromObject(mc)
	if err := s.markSavingPaused(ctx, key, true); err != nil {
		return nil, false, err
	}
	if err := runIn(ws, "mkdir -p /tmp/avsys && touch "+savingPausedMark); err != nil {
		s.Log.Warn("could not say in the workspace that saving is held", "server", mc.Name, "error", err)
	}
	release = func() {
		// Taken away in the workspace before saving is switched back on.
		if err := runIn(ws, "rm -f "+savingPausedMark); err != nil {
			s.Log.Warn("could not take away the note in the workspace that saving is held", "server", mc.Name, "error", err)
		}
		ctx := context.WithoutCancel(ctx)
		if _, err := s.rconFor(ctx, mc, "save-on", 15*time.Second); err != nil {
			s.Log.Error("could not switch saving back on; it will be retried when the panel next starts", "server", mc.Name, "namespace", mc.Namespace, "error", err)
			return
		}
		if err := s.markSavingPaused(ctx, key, false); err != nil {
			s.Log.Warn("could not clear the saving-paused note", "server", mc.Name, "error", err)
		}
	}
	if _, err := s.rconFor(ctx, mc, "save-off", 15*time.Second); err != nil {
		release()
		return nil, false, err
	}
	if _, err := s.rconFor(ctx, mc, "save-all flush", 5*time.Minute); err != nil {
		release()
		return nil, true, err
	}
	return release, true, nil
}

// markSavingPaused sets or clears the note that a game has been told to hold
// its saves.
func (s *Server) markSavingPaused(ctx context.Context, key client.ObjectKey, paused bool) error {
	mc := &avsysv1.MinecraftServer{}
	if err := s.Client.Get(ctx, key, mc); err != nil {
		return err
	}
	orig := mc.DeepCopy()
	if paused {
		if mc.Annotations == nil {
			mc.Annotations = map[string]string{}
		}
		mc.Annotations[avsysv1.AnnotationSavingPaused] = time.Now().UTC().Format(time.RFC3339)
	} else {
		delete(mc.Annotations, avsysv1.AnnotationSavingPaused)
	}
	return s.Client.Patch(ctx, mc, client.MergeFrom(orig))
}

// ResumeSaving switches saving back on for every game left holding its
// saves by a snapshot that was cut short: by the panel being stopped in the
// middle of one, or by the game not answering when it was over. It keeps
// looking until ctx ends, because a game that could not be reached now may be
// reachable in a minute, and one left with saving off loses everything at its
// next stop.
func (s *Server) ResumeSaving(ctx context.Context) {
	for {
		s.resumeSaving(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

func (s *Server) resumeSaving(ctx context.Context) {
	var all avsysv1.MinecraftServerList
	if err := s.Client.List(ctx, &all); err != nil {
		s.Log.Error("looking for games left with saving paused", "error", err)
		return
	}
	for i := range all.Items {
		mc := &all.Items[i]
		// Whatever is running right now set its own notes and will clear
		// them: an operation, or a request such as a world's download.
		if s.ops.busy(mc.Namespace, mc.Name) {
			continue
		}
		// A restore with nobody running it was cut short, by this panel's
		// predecessor being stopped in the middle of it. The note stays, and
		// keeps the game from being started; the server is made to say why.
		if restoreUnfinished(mc) && (mc.Status.Snapshots == nil || mc.Status.Snapshots.Error == "") {
			orig := mc.DeepCopy()
			if mc.Status.Snapshots == nil {
				mc.Status.Snapshots = &avsysv1.SnapshotStatus{}
			}
			mc.Status.Snapshots.Error = "A restore was interrupted when the panel restarted, so this server's files may be incomplete. Restore the snapshot again before starting the server; the state from before is in its newest snapshot."
			if createUnfinished(mc) {
				mc.Status.Snapshots.Error = "Creating this server did not finish, so files are missing. Delete the server and create it again."
			}
			if err := s.Client.Status().Patch(ctx, mc, client.MergeFrom(orig)); err != nil {
				s.Log.Error("could not report an interrupted restore", "server", mc.Name, "namespace", mc.Namespace, "error", err)
			} else {
				s.Log.Warn("found a restore that was interrupted", "server", mc.Name, "namespace", mc.Namespace)
			}
		}
		// A move cut short before it let go of the server's files has not
		// touched them: the server is put back as it was.
		if was, ok := mc.Annotations[avsysv1.AnnotationMoveWas]; ok && mc.Annotations[avsysv1.AnnotationMoving] == "" && !restoreUnfinished(mc) {
			if err := s.putBack(ctx, client.ObjectKeyFromObject(mc), was == string(avsysv1.StateRunning)); err != nil {
				s.Log.Error("could not put back a server whose move was cut short; trying again in a minute", "server", mc.Name, "namespace", mc.Namespace, "error", err)
			} else {
				s.Log.Warn("put back a server whose move was cut short before its files were let go of", "server", mc.Name, "namespace", mc.Namespace, "state", was)
			}
		}
		if _, paused := mc.Annotations[avsysv1.AnnotationSavingPaused]; !paused {
			continue
		}
		key := client.ObjectKeyFromObject(mc)
		switch mc.Status.Phase {
		case avsysv1.PhaseRunning:
			if _, err := s.rconFor(ctx, mc, "save-on", 15*time.Second); err != nil {
				s.Log.Error("could not switch saving back on after an interrupted snapshot; trying again in a minute", "server", mc.Name, "namespace", mc.Namespace, "error", err)
				continue
			}
		case avsysv1.PhaseStopped, avsysv1.PhaseSleeping:
			// No game is running, and the next one starts with saving on.
		default:
			// Starting or stopping: the game that was told to hold its saves
			// may still be there. Looked at again in a minute.
			continue
		}
		if err := s.markSavingPaused(ctx, key, false); err != nil {
			s.Log.Warn("could not clear the saving-paused note", "server", mc.Name, "error", err)
			continue
		}
		s.Log.Info("switched saving back on after an interrupted snapshot", "server", mc.Name, "namespace", mc.Namespace)
	}
}

// finishOperation records how a snapshot or restore ended on the server and
// tells open pages.
//
// subject is the snapshot the operation was about. newest is the latest
// snapshot taken of the server along the way, if any: for a restore that is
// the undo point, not the snapshot restored to.
func (s *Server) finishOperation(ctx context.Context, namespace, server, kind string, subject, newest *backup.Snapshot, opErr error) {
	s.finish(ctx, namespace, server, kind, subject, newest, opErr, false)
}

// finishUnsaved ends an operation that took no snapshot and restored none,
// leaving what the server says of its snapshots as it is.
func (s *Server) finishUnsaved(ctx context.Context, namespace, server, kind string, opErr error) {
	org, _ := s.orgOfNamespace(namespace)
	done := operationDone{Kind: kind, Org: org, Server: server}
	if opErr != nil {
		done.Error = plainly(opErr)
		s.Log.Error(kind+" failed", "namespace", namespace, "server", server, "error", opErr)
	}
	s.ops.end(namespace, server)
	s.Events.Publish(Event{Type: "operation.done", Namespace: namespace, Data: done})
}

// finish is finishOperation, with scheduled set for a run of the daily
// snapshot. One that completed is noted on the server as such even when it
// found nothing to save.
func (s *Server) finish(ctx context.Context, namespace, server, kind string, subject, newest *backup.Snapshot, opErr error, scheduled bool) {
	ctx = context.WithoutCancel(ctx)
	org, _ := s.orgOfNamespace(namespace)
	done := operationDone{Kind: kind, Org: org, Server: server, Snapshot: subject, Scheduled: scheduled}
	switch {
	case errors.Is(opErr, context.Canceled):
		done.Error, done.CalledOff = opErr.Error(), true
		s.Log.Info(kind+" called off", "namespace", namespace, "server", server)
	case opErr != nil:
		done.Error = plainly(opErr)
		s.Log.Error(kind+" failed", "namespace", namespace, "server", server, "error", opErr)
	}
	mc := &avsysv1.MinecraftServer{}
	if err := s.Client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: server}, mc); err == nil {
		orig := mc.DeepCopy()
		if mc.Status.Snapshots == nil {
			mc.Status.Snapshots = &avsysv1.SnapshotStatus{}
		}
		mc.Status.Snapshots.Error = done.Error
		if newest != nil {
			at := metav1.NewTime(newest.Time)
			mc.Status.Snapshots.LastTime, mc.Status.Snapshots.LastID = &at, newest.ID
		}
		if scheduled && opErr == nil {
			now := metav1.Now()
			mc.Status.Snapshots.LastRun = &now
		}
		if err := s.Client.Status().Patch(ctx, mc, client.MergeFrom(orig)); err != nil {
			s.Log.Error("recording a "+kind+" on the server", "server", server, "error", err)
		}
	}
	// The operation is over before anyone is told so. A page refetches its
	// list on this event, and must not be handed the operation as running.
	s.ops.end(namespace, server)
	s.Events.Publish(Event{Type: "operation.done", Namespace: namespace, Data: done})
}

// restoreSoftware copies the parts of a server's settings that a snapshot's
// files depend on. A restore puts them back with the files; what the server
// is given to run on (memory, storage, address, sleep) stays as it is now.
//
// The image and extra environment are left as they are as well. The record
// comes out of a repository that the server's own workspace can add to, and
// those two fields decide what code runs with what settings, which is an
// admin's call and not something to take from a file.
func restoreSoftware(dst, src *avsysv1.MinecraftServerSpec) {
	dst.Version, dst.Loader, dst.LoaderVersion = src.Version, src.Loader, src.LoaderVersion
	// What Java that version needs goes with it.
	dst.GameJava = src.GameJava
	// The ports opened for mods come and go with the mods: one that comes
	// back has the port it had then.
	dst.Ports = controller.FitModPortsLike(dst.Mods, src.Mods, dst.Ports, src.Ports)
	dst.Modpack, dst.Mods, dst.ResourcePack = src.Modpack, src.Mods, src.ResourcePack
	dst.DependenciesListed = src.DependenciesListed
	dst.Properties, dst.Ops, dst.Whitelist = src.Properties, src.Ops, src.Whitelist
	// The accounts of those players too, as the snapshot has them: a name
	// changed since is brought up to date by the panel, by account.
	dst.PlayerUUIDs = maps.Clone(src.PlayerUUIDs)
	// The world is the one it was then, from where it came then.
	dst.WorldOrigin = src.WorldOrigin.DeepCopy()
}

// getOperation says what is being done to a server's snapshots now, as a
// snapshot, restore or copy, or null. It is the panel's own record, quick
// to read, which a page starts from before the event stream tells it more.
func (s *Server) getOperation(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, mc, err := s.server(r, u, store.RoleViewer)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, s.ops.current(a.Namespace, mc.Name))
	return nil
}

// restoreSnapshot puts a server back to one of its own snapshots. The game is
// stopped for it, and what is there now is snapshotted first so that the
// restore can itself be undone.
func (s *Server) restoreSnapshot(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, mc, err := s.server(r, u, store.RoleAdmin)
	if err != nil {
		return err
	}
	if !s.Backups.Available() {
		return errNoBackups
	}
	// A server that was never completed has no state of its own to go back
	// to, or to save first.
	if createUnfinished(mc) {
		return errCreateIncomplete
	}
	snap, err := s.Backups.Get(r.Context(), a.Org.Slug, r.PathValue("id"))
	if err != nil {
		return snapshotError(err)
	}
	if snap.Server != mc.Name {
		return errBadRequest("That snapshot is of %s. A server can only be restored to its own snapshots.", snap.Server)
	}
	if controller.Archived(mc) {
		return errArchived
	}
	// A move that did not finish is finished by its own snapshot, which has
	// the workspace home too: any other would leave that out.
	if err := heldForMove(mc, snap.ID); err != nil {
		return err
	}
	op, ok := s.ops.begin(a.Namespace, a.Org.Slug, mc.Name, kindRestore, snap.ID)
	if !ok {
		return errBusy
	}
	started := *op
	work := func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, operationTimeout)
		defer cancel()
		undo, err := s.restore(ctx, a.Org.Slug, mc, snap, op, u.Username)
		s.finishOperation(ctx, a.Namespace, mc.Name, kindRestore, snap, undo, err)
		if err == nil {
			s.audit(ctx, u, a.Org, "snapshot.restore", mc.Name, snap.ID)
		}
		return err
	}
	if r.URL.Query().Get("wait") == "true" {
		if err := work(context.WithoutCancel(r.Context())); err != nil {
			return operationFailed(err)
		}
		writeJSON(w, http.StatusOK, snap)
		return nil
	}
	go func() { _ = work(context.Background()) }()
	writeJSON(w, http.StatusAccepted, started)
	return nil
}

// finishesMove says whether restoring this snapshot finishes the move it was
// taken for, or the unarchiving from the whole snapshot of an archive that
// freed its space, cut short before the files were put back. Only then does
// the workspace home go back too. Any other restore of it, as of any
// snapshot, leaves the home as it is now: tools put there since are not
// taken away.
func finishesMove(mc *avsysv1.MinecraftServer, snap *backup.Snapshot) bool {
	if mc.Annotations[avsysv1.AnnotationRestoring] != snap.ID {
		return false
	}
	switch {
	case snap.Trigger == backup.TriggerMove:
		return mc.Annotations[avsysv1.AnnotationMoving] != ""
	case snap.Trigger == backup.TriggerArchive:
		return snap.Whole
	}
	return false
}

// restore returns the snapshot it took of the state it replaced, once there
// is one, whether or not the rest then succeeded.
func (s *Server) restore(ctx context.Context, org string, mc *avsysv1.MinecraftServer, snap *backup.Snapshot, op *operation, by string) (undo *backup.Snapshot, err error) {
	key := client.ObjectKeyFromObject(mc)
	// As it is now that the claim is held, not as the request first saw it.
	if mc, err = s.fresh(ctx, mc); err != nil {
		return nil, err
	}
	// Checked again now that the claim is held: it may have changed.
	if err := heldForMove(mc, snap.ID); err != nil {
		return nil, err
	}
	whole := finishesMove(mc, snap)
	// Finishing a move puts it back as it was before the move stopped it.
	wasRunning := mc.Spec.State != avsysv1.StateStopped || (whole && mc.Annotations[avsysv1.AnnotationMoveWas] == string(avsysv1.StateRunning))

	// What a snapshot holds of the server's settings is read before anything
	// is touched, so that an unreadable snapshot stops here.
	record, err := s.recordOf(ctx, org, snap.ID)
	if err != nil {
		return nil, err
	}
	if err := s.settleRecord(ctx, mc, record); err != nil {
		return nil, err
	}

	s.setOperation(mc.Namespace, op, "Saving the current state first", 0)
	undo, err = s.takeSnapshot(ctx, org, mc, op, backup.TriggerPreRestore, by)
	if err != nil {
		return nil, failed(err, "the current state could not be saved first, so nothing was changed")
	}

	s.setOperation(mc.Namespace, op, "Stopping the server", 0)
	// Its pod is made again whether or not it was running, so that a shell
	// or file transfer already open to its files ends: what it wrote could
	// land among the restored ones. New ones wait for the restore.
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	if err := s.stopReplacing(ctx, key, stamp, nil); err != nil {
		return undo, err
	}
	if err := s.waitRestarted(ctx, key, stamp, stopWait); err != nil {
		return undo, failed(err, "the server did not stop")
	}
	if err := s.waitPhase(ctx, key, avsysv1.PhaseStopped, stopWait); err != nil {
		return undo, failed(err, "the server did not stop")
	}

	// Stopping replaces the pod with one that has only the workspace. That
	// pod may take a while to be scheduled and have its volume attached.
	ws, err := s.dialWorkspaceWithin(ctx, mc.Namespace, mc.Name, 5*time.Minute)
	if err != nil {
		return undo, failed(err, "the server was stopped, but the server's files did not become reachable, so nothing was restored")
	}
	defer ws.Close()
	// From here the files are in between two states until the restore is
	// done. That is written on the server itself, where a panel that
	// replaces this one will find it: the game is not started on such files.
	if err := s.markRestoring(ctx, key, snap.ID); err != nil {
		return undo, err
	}
	s.setOperation(mc.Namespace, op, "Restoring files", 0)
	last := time.Time{}
	put := s.Backups.Restore
	if whole {
		put = s.Backups.RestoreWhole
	}
	err = put(ctx, org, ws, snap.ID, func(p backup.Progress) {
		if time.Since(last) < 500*time.Millisecond {
			return
		}
		last = time.Now()
		s.setOperation(mc.Namespace, op, "Restoring files", p.Percent)
	})
	// The picture may have come with the files, or gone with them. What was
	// read before, perhaps from an empty volume, is not kept.
	s.serverIcons.forget(mc.Namespace + "/" + mc.Name)
	if err != nil {
		// The server is left stopped: its files are in an unknown state and
		// starting the game on them could make it worse.
		return undo, failed(err, "restoring files failed and the server was left stopped; the state from before is in the newest snapshot")
	}

	// The settings go on before the mark comes off. With the mark in place
	// the game is not started, so a server whose files are back but whose
	// settings could not be applied stays held, and says why, instead of
	// starting on a version or mod list that does not match its files.
	s.setOperation(mc.Namespace, op, "Applying settings", 100)
	err = s.patchSpec(ctx, key, func(spec *avsysv1.MinecraftServerSpec) {
		restoreSoftware(spec, &record.Spec)
		if wasRunning {
			spec.State = avsysv1.StateRunning
		}
	})
	if err != nil {
		return undo, failed(err, "the files were restored, but the settings that go with them could not be applied; restore again")
	}
	// The operators in the files are the ones of then, and so is the note
	// of which of them the panel made.
	if err := s.noteRoleLists(ctx, key, record.roleListNotes()); err != nil {
		return undo, failed(err, "the files and settings were restored, but the note of who was made an operator could not be put back; restore again")
	}
	if err := s.markRestoring(ctx, key, ""); err != nil {
		return undo, failed(err, "the files and settings were restored, but the server could not be released to start; restore again")
	}
	return undo, nil
}

// settleRecord readies the settings a snapshot recorded to be put back on
// its server with its files, before anything is touched. A snapshot from
// before servers were kept on one version may say "Latest": the server is
// put on the newest there is now, and kept there. The settings then get the
// same checks as settings typed into the panel.
func (s *Server) settleRecord(ctx context.Context, mc *avsysv1.MinecraftServer, record *snapshotRecord) error {
	if record.Spec.Version == "LATEST" && record.Spec.Modpack == nil {
		if err := s.settleLatest(ctx, &record.Spec); err != nil {
			return failed(err, "the newest game version, which the snapshot asks for, could not be found, so nothing was changed")
		}
		s.resolveJava(ctx, &record.Spec)
	}
	restored := mc.Spec.DeepCopy()
	restoreSoftware(restored, &record.Spec)
	if err := s.validateSpec(ctx, mc.Namespace, mc.Name, restored); err != nil {
		return failed(err, "the snapshot's settings are not valid here")
	}
	return nil
}

// recordOf reads what a snapshot holds of its server's settings.
func (s *Server) recordOf(ctx context.Context, org, id string) (*snapshotRecord, error) {
	raw, err := s.Backups.Record(ctx, org, id)
	if err != nil {
		return nil, failed(err, "the snapshot's record of the server could not be read")
	}
	record := &snapshotRecord{}
	if err := json.Unmarshal(raw, record); err != nil {
		return nil, failed(err, "the snapshot's record of the server is unreadable")
	}
	return record, nil
}

// dialWorkspaceWithin keeps trying to reach a server's workspace for as long
// as it may reasonably take a new pod to start.
func (s *Server) dialWorkspaceWithin(ctx context.Context, namespace, server string, limit time.Duration) (*ssh.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for {
		ws, err := s.Gateway.DialWorkspace(ctx, namespace, server)
		if err == nil {
			return ws, nil
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(2 * time.Second):
		}
	}
}

// patchSpec applies a change to a server's spec on top of its current state.
func (s *Server) patchSpec(ctx context.Context, key client.ObjectKey, change func(*avsysv1.MinecraftServerSpec)) error {
	mc := &avsysv1.MinecraftServer{}
	if err := s.Client.Get(ctx, key, mc); err != nil {
		return err
	}
	orig := mc.DeepCopy()
	change(&mc.Spec)
	return s.Client.Patch(ctx, mc, client.MergeFrom(orig))
}

func (s *Server) waitPhase(ctx context.Context, key client.ObjectKey, want avsysv1.Phase, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		mc := &avsysv1.MinecraftServer{}
		if err := s.Client.Get(ctx, key, mc); err != nil {
			return err
		}
		if mc.Status.Phase == want {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("still %s after %s", mc.Status.Phase, timeout)
		case <-time.After(time.Second):
		}
	}
}

// snapshotByID finds the snapshot an ID, or the start of one, names, if it
// names exactly one.
func snapshotByID(list []backup.Snapshot, id string) *backup.Snapshot {
	if len(id) < 8 {
		return nil
	}
	var found *backup.Snapshot
	for i := range list {
		if strings.HasPrefix(list[i].ID, id) {
			if found != nil {
				return nil
			}
			found = &list[i]
		}
	}
	return found
}

// maxSnapshotsAtOnce is how many snapshots one request may delete.
const maxSnapshotsAtOnce = 500

// deleteSnapshots removes several snapshots at once: all of them, or, if any
// is unknown or in use, none. They go in one pass over the repository,
// where deleting them one by one would go through all of it for each.
func (s *Server) deleteSnapshots(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, err := s.org(r, u, store.RoleAdmin)
	if err != nil {
		return err
	}
	if !s.Backups.Available() {
		return errNoBackups
	}
	var in struct{ IDs []string }
	if err := decode(r, &in); err != nil {
		return err
	}
	if len(in.IDs) == 0 {
		return errBadRequest("Name the snapshots to delete: send {\"ids\": [...]}.")
	}
	if len(in.IDs) > maxSnapshotsAtOnce {
		return errBadRequest("At most %d snapshots can be deleted at once.", maxSnapshotsAtOnce)
	}
	// Looked up in one listing, not one for each.
	list, err := s.Backups.List(r.Context(), a.Org.Slug)
	if err != nil {
		return snapshotError(err)
	}
	snaps := make([]*backup.Snapshot, 0, len(in.IDs))
	seen := map[string]bool{}
	for _, id := range in.IDs {
		snap := snapshotByID(list, id)
		if snap == nil {
			return &Error{Status: http.StatusNotFound, Code: "not_found", Message: fmt.Sprintf("There is no snapshot %q. Nothing was deleted.", id)}
		}
		if isTemplate(snap) {
			return errTemplateVersion
		}
		if !seen[snap.ID] {
			seen[snap.ID] = true
			snaps = append(snaps, snap)
		}
	}
	for _, snap := range snaps {
		release, ok := s.ops.remove(a.Namespace, snap.ID)
		if !ok {
			return &Error{Status: http.StatusConflict, Code: "in_use", Message: fmt.Sprintf("The snapshot of %s from %s is being restored. Nothing was deleted.", snap.Server, snap.Time.Format("2 Jan 15:04"))}
		}
		defer release()
		if held, err := s.heldIn(r.Context(), a.Namespace, snap.ID); err != nil {
			return err
		} else if held != "" {
			return &Error{Status: http.StatusConflict, Code: "in_use", Message: fmt.Sprintf("%s still needs the snapshot of %s from %s. Nothing was deleted. Restore it first.", held, snap.Server, snap.Time.Format("2 Jan 15:04"))}
		}
	}
	// Kept a while in the bin, unless the panel keeps none.
	days, err := s.binSnapshots(context.WithoutCancel(r.Context()), a, u, snaps)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]int{"deleted": len(snaps), "keptDays": days})
	return nil
}

// deleteSnapshot deletes one snapshot: into the bin, for as long as the panel
// keeps deleted ones, and then for good. Nothing else ever removes a
// snapshot of a server that has been deleted.
func (s *Server) deleteSnapshot(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, err := s.org(r, u, store.RoleAdmin)
	if err != nil {
		return err
	}
	if !s.Backups.Available() {
		return errNoBackups
	}
	snap, err := s.Backups.Get(r.Context(), a.Org.Slug, r.PathValue("id"))
	if err != nil {
		return snapshotError(err)
	}
	if isTemplate(snap) {
		return errTemplateVersion
	}
	release, ok := s.ops.remove(a.Namespace, snap.ID)
	if !ok {
		return &Error{Status: http.StatusConflict, Code: "in_use", Message: "This snapshot is being restored. Wait for that to finish."}
	}
	defer release()
	if held, err := s.heldIn(r.Context(), a.Namespace, snap.ID); err != nil {
		return err
	} else if held != "" {
		return &Error{Status: http.StatusConflict, Code: "in_use", Message: fmt.Sprintf("%s still needs this snapshot. Restore it first.", held)}
	}
	// Kept a while in the bin, unless the panel keeps none.
	if _, err := s.binSnapshots(context.WithoutCancel(r.Context()), a, u, []*backup.Snapshot{snap}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
