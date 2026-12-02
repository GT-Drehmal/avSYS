package api

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/controller"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// A server made before the panel listed what Modrinth content needs has the
// image download it at each start, and can get a second copy of a mod it
// has as an upload or a fork. The panel moves each such server to listing
// it by itself: one at a time, while it is not running, by the same change
// a PATCH naming dependenciesListed makes.

var (
	// listOlderFirst is how long after the panel starts it first looks, for
	// what the controller says of each server to be current; listOlderEvery
	// how often it looks again.
	listOlderFirst = time.Minute
	listOlderEvery = 10 * time.Minute
	// listOlderRetry is how long a server whose move failed (Modrinth not
	// answering, say) waits for the next try.
	listOlderRetry = 4 * time.Hour
	// listOlderTime bounds one server's move, Modrinth's answers included.
	listOlderTime = 10 * time.Minute
)

// RunListOlder moves older servers to listed dependencies, until ctx ends.
func (s *Server) RunListOlder(ctx context.Context) {
	wait := listOlderFirst
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		s.listOlderRound(ctx, time.Now())
		wait = listOlderEvery
	}
}

// olderToList says a server is one the panel is to move: made before it
// listed what content needs, with Modrinth content, and no modpack (whose
// mods are the pack's). Its own env saying how the image downloads them is
// taken off with the move when it says "none" (the workaround from #337)
// or "required" (what the image did anyway); any other value is a choice
// the panel's list would not keep, and the server is left as it is.
func olderToList(mc *avsysv1.MinecraftServer) bool {
	if mc.Spec.DependenciesListed || mc.Spec.Modpack != nil || !mc.DeletionTimestamp.IsZero() {
		return false
	}
	for _, e := range mc.Spec.Env {
		if v := strings.ToLower(strings.TrimSpace(e.Value)); e.Name == controller.DependencyEnv && (e.ValueFrom != nil || (v != "none" && v != "required")) {
			return false
		}
	}
	return slices.ContainsFunc(mc.Spec.Mods, func(m avsysv1.ContentRef) bool { return m.Source == avsysv1.SourceModrinth })
}

// notRunning says nothing of a server runs for players now, nor is about
// to: what is changed takes effect at its next start, with nothing waiting
// for a restart.
func notRunning(mc *avsysv1.MinecraftServer) bool {
	switch mc.Status.Phase {
	case avsysv1.PhaseStopped:
		// Asked to start, it is about to.
		return mc.Spec.State != avsysv1.StateRunning
	case avsysv1.PhaseSleeping, avsysv1.PhaseError:
		return true
	}
	return false
}

func (s *Server) listOlderRound(ctx context.Context, now time.Time) {
	var all avsysv1.MinecraftServerList
	var reader client.Reader = s.Client
	if s.Reader != nil {
		reader = s.Reader
	}
	if err := reader.List(ctx, &all); err != nil {
		s.Log.Warn("looking for servers to list what their content needs", "error", err)
		return
	}
	for i := range all.Items {
		mc := &all.Items[i]
		if ctx.Err() != nil {
			return
		}
		if !olderToList(mc) || !notRunning(mc) || s.filesInFlux(mc) {
			continue
		}
		key := client.ObjectKeyFromObject(mc).String()
		if next, ok := s.olderTries.Load(key); ok && now.Before(next.(time.Time)) {
			continue
		}
		one, cancel := context.WithTimeout(ctx, listOlderTime)
		err := s.listOlder(one, mc)
		cancel()
		if err == nil {
			s.olderTries.Delete(key)
			continue
		}
		// Its files not reachable for now (its workspace not up, say): the
		// next round tries again.
		if errors.Is(err, errFilesUnknown) {
			s.Log.Info("what a server's content needs is not listed yet: its files could not be read; nothing was changed", "server", key)
			continue
		}
		s.olderTries.Store(key, now.Add(listOlderRetry))
		s.Log.Warn("what a server's content needs is not listed yet; nothing was changed", "server", key, "error", err, "retry", listOlderRetry)
	}
}

// listOlder moves one server: every Modrinth entry's needs are worked out,
// the flag is set and its env for it taken off, in one write, or nothing is
// written. It is noted in the server's activity, as done by the panel.
func (s *Server) listOlder(ctx context.Context, mc *avsysv1.MinecraftServer) error {
	slug, ok := s.orgOfNamespace(mc.Namespace)
	if !ok {
		return nil
	}
	org, err := s.Store.OrgBySlug(ctx, slug)
	if err != nil {
		return err
	}
	a := &access{Org: org, Role: store.RoleOwner, Namespace: mc.Namespace}
	// A restore, import or the like under way: next round.
	release, err := s.changing(mc, false)
	if err != nil {
		return nil
	}
	defer release()
	unlock := s.lockContent(client.ObjectKeyFromObject(mc))
	defer unlock()
	var previous *avsysv1.MinecraftServerSpec
	for attempt := 1; ; attempt++ {
		// As it is now: started, or changed, since the round read it, it
		// waits for the next.
		if mc, err = s.live(ctx, mc); err != nil {
			return err
		}
		if !olderToList(mc) || !notRunning(mc) || s.filesInFlux(mc) {
			return nil
		}
		if previous, err = s.mergeSpec(ctx, a, mc, []byte(`{"dependenciesListed":true}`)); err != nil {
			return err
		}
		noteRemovals(mc, previous)
		if err = s.Client.Update(ctx, mc); !apierrors.IsConflict(err) || attempt == 3 {
			break
		}
	}
	if apierrors.IsConflict(err) {
		return nil // changed under it three times: tried again next round
	}
	if err != nil {
		return err
	}
	var added []string
	for _, m := range mc.Spec.Mods {
		if m.Dependency && !slices.ContainsFunc(previous.Mods, func(p avsysv1.ContentRef) bool { return p.Project == m.Project }) {
			added = append(added, cmp.Or(m.Title, m.Project))
		}
	}
	s.audit(ctx, nil, org, "content.dependencies", mc.Name, strings.Join(added, ", "))
	s.Log.Info("listed what a server's content needs", "server", client.ObjectKeyFromObject(mc).String(), "added", added)
	return nil
}
