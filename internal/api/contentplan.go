package api

import (
	"archive/zip"
	"context"
	"net/http"
	"path"
	"slices"
	"sync"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/controller"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// A change to a server's content asked for as a dry run (?dryRun=true) is
// worked out by the same code as the change, then not made: the answer is
// what it would do to the list beyond what was asked (contentPlan).

// contentPlan is what a change does to a server's content beyond what it
// asks for.
type contentPlan struct {
	// Adds are what the panel adds for what needs them.
	Adds []plannedEntry `json:"adds"`
	// Has are what content added needs that the server has already.
	Has []plannedEntry `json:"has"`
	// Changes are what something needs whose version the panel changes.
	Changes []plannedEntry `json:"changes"`
	// Removes are what the panel added that nothing needs now.
	Removes []plannedEntry `json:"removes"`
}

type plannedEntry struct {
	Project     string `json:"project"`
	Title       string `json:"title"`
	IconURL     string `json:"iconUrl,omitempty"`
	VersionName string `json:"versionName,omitempty"`
	// From is, for a change, the version it was at.
	From string `json:"from,omitempty"`
	// NeededBy are the titles of what needs it, newly.
	NeededBy []string `json:"neededBy,omitempty"`
}

// plannedUpload is a file a dry run of a new server is to count as uploaded
// once the server is made, as the New server form uploads them: with the
// mod IDs POST /orgs/{org}/content/ids read from it.
type plannedUpload struct {
	Name     string              `json:"name"`
	Kind     avsysv1.ContentKind `json:"kind"`
	Provides []string            `json:"provides"`
}

type planKey struct{}

// planNotes is what a dry run notes as the change is worked out.
type planNotes struct {
	mu sync.Mutex
	// asked is each entry's version as the request had it.
	asked map[string]string
	// found are the files in the server's folders that content added
	// needs, by title, with what needs each.
	found   map[string][]string
	uploads []plannedUpload
}

// planning is r with a dry run's notes, when it asks for one.
func planning(r *http.Request) (*http.Request, bool) {
	if r.URL.Query().Get("dryRun") != "true" {
		return r, false
	}
	return r.WithContext(context.WithValue(r.Context(), planKey{}, &planNotes{found: map[string][]string{}})), true
}

func notesOf(ctx context.Context) *planNotes {
	n, _ := ctx.Value(planKey{}).(*planNotes)
	return n
}

// noteAsked notes the versions a request asks for.
func noteAsked(ctx context.Context, spec *avsysv1.MinecraftServerSpec) {
	if n := notesOf(ctx); n != nil {
		n.mu.Lock()
		defer n.mu.Unlock()
		n.asked = map[string]string{}
		for _, m := range spec.Mods {
			n.asked[m.Project] = m.Version
		}
	}
}

// noteFound notes a file in the server's folders that by needs.
func noteFound(ctx context.Context, f *FoundFile, by string) {
	if n := notesOf(ctx); n != nil {
		n.mu.Lock()
		defer n.mu.Unlock()
		title := cmpOr(f.Title, path.Base(f.Path))
		if !slices.Contains(n.found[title], by) {
			n.found[title] = append(n.found[title], by)
		}
	}
}

// answerPlan answers a dry run of a change whose content is spec, with the
// uploads the request says follow it, from previous (nil for a new server).
func (s *Server) answerPlan(w http.ResponseWriter, r *http.Request, spec, previous *avsysv1.MinecraftServerSpec) error {
	n := notesOf(r.Context())
	for _, u := range n.uploads {
		listUpload(spec, avsysv1.ContentRef{Source: avsysv1.SourceUpload, Kind: u.Kind, Project: u.Name, Title: u.Name, Provides: u.Provides})
	}
	writeJSON(w, http.StatusOK, planOf(spec, previous, n))
	return nil
}

// planOf is what changed from previous to spec beyond what was asked.
func planOf(spec, previous *avsysv1.MinecraftServerSpec, n *planNotes) contentPlan {
	key := func(m *avsysv1.ContentRef) string { return string(m.Source) + "|" + m.Project }
	before := map[string]*avsysv1.ContentRef{}
	if previous != nil {
		for i := range previous.Mods {
			before[key(&previous.Mods[i])] = &previous.Mods[i]
		}
	}
	titles := map[string]string{}
	for _, m := range spec.Mods {
		titles[m.Project] = cmpOr(m.Title, m.Project)
	}
	titled := func(by []string) []string {
		out := make([]string, 0, len(by))
		for _, p := range by {
			out = append(out, cmpOr(titles[p], p))
		}
		return out
	}
	plan := contentPlan{Adds: []plannedEntry{}, Has: []plannedEntry{}, Changes: []plannedEntry{}, Removes: []plannedEntry{}}
	after := map[string]bool{}
	for _, m := range spec.Mods {
		after[key(&m)] = true
		was := before[key(&m)]
		entry := plannedEntry{Project: m.Project, Title: cmpOr(m.Title, m.Project), IconURL: m.IconURL, VersionName: m.VersionName}
		if was == nil && m.Dependency {
			entry.NeededBy = titled(m.NeededBy)
			plan.Adds = append(plan.Adds, entry)
			continue
		}
		if was != nil && len(m.NeededBy) > 0 && was.Version != m.Version && n.asked[m.Project] != m.Version {
			change := entry
			change.From, change.NeededBy = cmpOr(was.VersionName, was.Version), titled(m.NeededBy)
			plan.Changes = append(plan.Changes, change)
		}
		if newly := slices.DeleteFunc(slices.Clone(m.NeededBy), func(by string) bool { return was != nil && slices.Contains(was.NeededBy, by) }); len(newly) > 0 {
			entry.NeededBy = titled(newly)
			plan.Has = append(plan.Has, entry)
		}
	}
	for title, by := range n.found {
		plan.Has = append(plan.Has, plannedEntry{Title: title, NeededBy: titled(by)})
	}
	if previous != nil {
		for _, p := range previous.Mods {
			if p.Dependency && !after[key(&p)] {
				plan.Removes = append(plan.Removes, plannedEntry{Project: p.Project, Title: cmpOr(p.Title, p.Project), IconURL: p.IconURL, VersionName: p.VersionName})
			}
		}
	}
	return plan
}

// listUpload puts an upload on a server's list, in place of one of its
// name, and of a dependency the panel added that it is.
func listUpload(spec *avsysv1.MinecraftServerSpec, entry avsysv1.ContentRef) {
	mods := spec.Mods[:0:0]
	for _, m := range spec.Mods {
		if m.Source != avsysv1.SourceUpload || m.Project != entry.Project {
			mods = append(mods, m)
		}
	}
	spec.Mods = append(mods, entry)
	if controller.ListsDependencies(spec) {
		replaceProvided(spec, func(m *avsysv1.ContentRef) bool {
			return m.Source == avsysv1.SourceUpload && m.Project == entry.Project
		})
	}
}

// contentIDs says what mod IDs a mod or plugin file gives, as an upload of
// it would be noted to: for a dry run of a new server that is given it.
func (s *Server) contentIDs(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if _, err := s.org(r, u, store.RoleAdmin); err != nil {
		return err
	}
	tmp, size, err := spool(http.MaxBytesReader(w, r.Body, maxJar), maxJar)
	if err != nil {
		return errBadRequest("The file did not arrive: %v.", err)
	}
	defer tmp.Close()
	// One that is not a .jar gives nothing: its upload says so.
	ids := []string{}
	if zr, err := zip.NewReader(tmp, size); err == nil {
		ids = append(ids, modIDs(zr)...)
	}
	writeJSON(w, http.StatusOK, map[string][]string{"provides": ids})
	return nil
}
