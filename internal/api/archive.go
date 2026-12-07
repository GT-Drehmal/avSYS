package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/backup"
	"github.com/GT-Drehmal/avSYS/internal/controller"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// Archiving a server, and bringing it back: the operations that hold it
// meanwhile.
const (
	kindArchive   = "archive"
	kindUnarchive = "unarchive"
)

var (
	// errArchived is the answer to anything that would run an archived
	// server's game or reach its files.
	errArchived       = &Error{Status: http.StatusConflict, Code: "archived", Message: "This server is archived. Unarchive it first."}
	errArchivingNow   = &Error{Status: http.StatusConflict, Code: "archiving", Message: "This server is being archived. Wait for that to finish."}
	errUnarchivingNow = &Error{Status: http.StatusConflict, Code: "unarchiving", Message: "This server is being unarchived. Wait for that to finish."}
)

// archivedView says how a server was archived: "kept" with its files, or
// "freed" with only its snapshots. Empty when it is not.
func archivedView(mc *avsysv1.MinecraftServer) string {
	return mc.Annotations[avsysv1.AnnotationArchived]
}

// archiveServer puts a server away. It is stopped, a snapshot is taken of it
// where snapshots are set up, and it is marked archived: the controller then
// removes its pod, and its volume too when asked to free its space. Its
// address, settings, snapshots and schedules stay. It answers at once; with
// ?wait=true when it is done.
func (s *Server) archiveServer(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, mc, err := s.server(r, u, store.RoleAdmin)
	if err != nil {
		return err
	}
	var req struct {
		Free bool `json:"free"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return errBadRequest("The request is not valid JSON.")
		}
	}
	if controller.Archived(mc) {
		return &Error{Status: http.StatusConflict, Code: "archived", Message: fmt.Sprintf("%s is archived already.", mc.Name)}
	}
	if err := unfinished(mc); err != nil {
		return err
	}
	// Its files are then only in its snapshots.
	if req.Free && !s.Backups.Available() {
		return errNoBackups
	}
	op, ok := s.ops.begin(a.Namespace, a.Org.Slug, mc.Name, kindArchive, "")
	if !ok {
		if running := s.ops.current(a.Namespace, mc.Name); running != nil {
			return heldBy(running.Kind)
		}
		return errBusy
	}
	started := *op
	how := controller.ArchivedKept
	if req.Free {
		how = controller.ArchivedFreed
	}
	work := func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, operationTimeout)
		defer cancel()
		snap, err := s.archive(ctx, a.Org.Slug, mc, how, op, u.Username)
		s.finishOperation(ctx, a.Namespace, mc.Name, kindArchive, snap, snap, err)
		if err == nil {
			detail := "kept its files"
			if req.Free {
				detail = "freed its space"
			}
			if snap != nil {
				detail += "; snapshot " + snap.ID
			}
			s.audit(ctx, u, a.Org, "server.archive", mc.Name, detail)
		}
		return err
	}
	if r.URL.Query().Get("wait") == "true" {
		if err := work(context.WithoutCancel(r.Context())); err != nil {
			return operationFailed(err)
		}
		now, err := s.fresh(r.Context(), mc)
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, s.view(a.Role, now))
		return nil
	}
	go func() { _ = work(context.Background()) }()
	writeJSON(w, http.StatusAccepted, started)
	return nil
}

// archive does the archiving, holding the server's claim. The snapshot it
// returns is the one taken now, if the files had changed since the newest.
func (s *Server) archive(ctx context.Context, org string, mc *avsysv1.MinecraftServer, how string, op *operation, by string) (*backup.Snapshot, error) {
	key := client.ObjectKeyFromObject(mc)
	mc, err := s.fresh(ctx, mc)
	if err != nil {
		return nil, err
	}
	if controller.Archived(mc) {
		return nil, fmt.Errorf("it is archived already")
	}
	if err := unfinished(mc); err != nil {
		return nil, err
	}
	s.setOperation(mc.Namespace, op, "Stopping the server", 0)
	s.lines.hangUp(key.Namespace + "/" + key.Name)
	if err := s.stopAwake(ctx, key); err != nil {
		return nil, err
	}
	if err := s.waitPhase(ctx, key, avsysv1.PhaseStopped, stopWait); err != nil {
		return nil, failed(err, "the server did not stop")
	}
	// Everything it has is in a snapshot before it is put away, so that it
	// can be deleted, copied or brought back without its files. Where its
	// volume goes, that is all there will be of them: the snapshot is whole,
	// its workspace home with it, and taken even where nothing changed.
	var snap *backup.Snapshot
	if s.Backups.Available() {
		snap, err = s.takeSnapshotWith(ctx, org, mc, op, backup.TriggerArchive, by, mc.Name, how == controller.ArchivedFreed)
		switch {
		case errors.Is(err, backup.ErrUnchanged):
			snap, err = nil, nil
		case err != nil:
			return nil, failed(err, "the snapshot failed, so the server was stopped but not archived")
		}
	}
	s.setOperation(mc.Namespace, op, "Archiving", 100)
	if err := s.markArchived(ctx, key, how); err != nil {
		return snap, err
	}
	s.workspaces.drop(key.Namespace, key.Name)
	return snap, nil
}

// stopAwake stops a server, asleep or not.
func (s *Server) stopAwake(ctx context.Context, key client.ObjectKey) error {
	mc := &avsysv1.MinecraftServer{}
	if err := s.Client.Get(ctx, key, mc); err != nil {
		return err
	}
	orig := mc.DeepCopy()
	mc.Spec.State = avsysv1.StateStopped
	delete(mc.Annotations, avsysv1.AnnotationAsleep)
	return s.Client.Patch(ctx, mc, client.MergeFrom(orig))
}

// markArchived marks a server archived as how says, or takes the mark off
// when how is empty.
func (s *Server) markArchived(ctx context.Context, key client.ObjectKey, how string) error {
	mc := &avsysv1.MinecraftServer{}
	if err := s.Client.Get(ctx, key, mc); err != nil {
		return err
	}
	orig := mc.DeepCopy()
	if how == "" {
		delete(mc.Annotations, avsysv1.AnnotationArchived)
	} else {
		if mc.Annotations == nil {
			mc.Annotations = map[string]string{}
		}
		mc.Annotations[avsysv1.AnnotationArchived] = how
	}
	return s.Client.Patch(ctx, mc, client.MergeFrom(orig))
}

// unarchiveServer brings an archived server back, stopped. One that kept its
// files is back at once. One whose space was freed is made again from its
// newest snapshot, which the request names as the one it was shown: that is
// what comes back.
func (s *Server) unarchiveServer(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, mc, err := s.server(r, u, store.RoleAdmin)
	if err != nil {
		return err
	}
	if !controller.Archived(mc) {
		return &Error{Status: http.StatusConflict, Code: "not_archived", Message: fmt.Sprintf("%s is not archived.", mc.Name)}
	}
	if !controller.SpaceFreed(mc) {
		release, err := s.changing(mc, true)
		if err != nil {
			return err
		}
		defer release()
		if err := s.markArchived(r.Context(), client.ObjectKeyFromObject(mc), ""); err != nil {
			return err
		}
		s.audit(r.Context(), u, a.Org, "server.unarchive", mc.Name, "")
		now, err := s.fresh(r.Context(), mc)
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, s.view(a.Role, now))
		return nil
	}

	var req struct {
		Snapshot string `json:"snapshot"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return errBadRequest("The request is not valid JSON.")
		}
	}
	snap, record, err := s.newestToMoveFrom(r.Context(), a.Org.Slug, mc.Name)
	if err != nil {
		return err
	}
	if len(req.Snapshot) < 8 || !strings.HasPrefix(snap.ID, req.Snapshot) {
		return &Error{Status: http.StatusConflict, Code: "snapshot_changed", Message: fmt.Sprintf("The newest snapshot of %s is now one from %s. Look again before unarchiving it.", mc.Name, snap.Time.UTC().Format("2006-01-02 15:04 MST"))}
	}
	if err := s.settleRecord(r.Context(), mc, record); err != nil {
		return operationFailed(err)
	}
	// Its old volume has to be gone before a new one is made.
	pvc := &corev1.PersistentVolumeClaim{}
	if err := s.nodeReader().Get(r.Context(), client.ObjectKey{Namespace: a.Namespace, Name: controller.DataPVCName(mc.Name)}, pvc); err == nil {
		return &Error{Status: http.StatusConflict, Code: "freeing", Message: "Its space is still being freed. Try again in a minute."}
	} else if !apierrors.IsNotFound(err) {
		return err
	}
	op, ok := s.ops.begin(a.Namespace, a.Org.Slug, mc.Name, kindUnarchive, snap.ID)
	if !ok {
		return errBusy
	}
	started := *op
	work := func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, operationTimeout)
		defer cancel()
		err := s.unarchiveFrom(ctx, a.Org.Slug, mc, snap, record, op)
		s.finishUnsaved(ctx, a.Namespace, mc.Name, kindUnarchive, err)
		if err == nil {
			s.audit(ctx, u, a.Org, "server.unarchive", mc.Name, fmt.Sprintf("from snapshot %s of %s", shortID(snap.ID), snap.Time.UTC().Format(time.RFC3339)))
		}
		return err
	}
	if r.URL.Query().Get("wait") == "true" {
		if err := work(context.WithoutCancel(r.Context())); err != nil {
			return operationFailed(err)
		}
		now, err := s.fresh(r.Context(), mc)
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, s.view(a.Role, now))
		return nil
	}
	go func() { _ = work(context.Background()) }()
	writeJSON(w, http.StatusAccepted, started)
	return nil
}

// unarchiveFrom makes a server whose space was freed again from a snapshot,
// holding its claim: a new volume is made, the snapshot's files are put in
// it, and the server is left stopped. The game is held off until they are
// all there. Cut short, the server says a restore did not finish, and
// restoring the snapshot finishes it.
func (s *Server) unarchiveFrom(ctx context.Context, org string, mc *avsysv1.MinecraftServer, snap *backup.Snapshot, record *snapshotRecord, op *operation) error {
	key := client.ObjectKeyFromObject(mc)
	mc, err := s.fresh(ctx, mc)
	if err != nil {
		return err
	}
	if !controller.SpaceFreed(mc) {
		return fmt.Errorf("it is not archived with its space freed any more")
	}
	s.setOperation(mc.Namespace, op, "Making its volume", 0)
	orig := mc.DeepCopy()
	delete(mc.Annotations, avsysv1.AnnotationArchived)
	mc.Annotations[avsysv1.AnnotationRestoring] = snap.ID
	mc.Spec.State = avsysv1.StateStopped
	if err := s.Client.Patch(ctx, mc, client.MergeFrom(orig)); err != nil {
		return err
	}
	ws, err := s.dialWorkspaceWithin(ctx, mc.Namespace, mc.Name, 10*time.Minute)
	if err != nil {
		return failed(err, "its new volume was not ready; restore snapshot %s to finish unarchiving it", shortID(snap.ID))
	}
	defer ws.Close()
	s.setOperation(mc.Namespace, op, "Putting its files back", 0)
	last := time.Time{}
	put := s.Backups.Restore
	if snap.KeepsHome() {
		put = s.Backups.RestoreWhole
	}
	err = put(ctx, org, ws, snap.ID, func(p backup.Progress) {
		if time.Since(last) < 500*time.Millisecond {
			return
		}
		last = time.Now()
		s.setOperation(mc.Namespace, op, "Putting its files back", p.Percent)
	})
	s.serverIcons.forget(key.Namespace + "/" + key.Name)
	if err != nil {
		return failed(err, "putting its files back failed; restore snapshot %s to finish unarchiving it", shortID(snap.ID))
	}
	s.setOperation(mc.Namespace, op, "Finishing", 100)
	if err := s.patchSpec(ctx, key, func(spec *avsysv1.MinecraftServerSpec) { restoreSoftware(spec, &record.Spec) }); err != nil {
		return failed(err, "the files are back, but the settings that go with them could not be applied; restore snapshot %s to finish unarchiving it", shortID(snap.ID))
	}
	if err := s.noteRoleLists(ctx, key, record.roleListNotes()); err != nil {
		return failed(err, "the files and settings are back, but the note of who was made an operator could not be; restore snapshot %s to finish unarchiving it", shortID(snap.ID))
	}
	return s.markRestoring(ctx, key, "")
}
