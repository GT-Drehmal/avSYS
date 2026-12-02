package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/pkg/sftp"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
)

// planned is a dry run's answer.
func planned(t *testing.T, p *panel, method, path, body string) contentPlan {
	t.Helper()
	rec := p.send("owner", method, path, []byte(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("dry run: %d %s", rec.Code, rec.Body)
	}
	var plan contentPlan
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	return plan
}

// said is a part of a plan as "title (needed by a, b)", or "title from -> to".
func said(entries []plannedEntry) []string {
	out := []string{}
	for _, e := range entries {
		s := e.Title
		if e.From != "" {
			s += " " + e.From + " -> " + e.VersionName
		}
		if len(e.NeededBy) > 0 {
			s += " (needed by " + strings.Join(e.NeededBy, ", ") + ")"
		}
		out = append(out, s)
	}
	return out
}

func wantSaid(t *testing.T, what string, got []plannedEntry, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if g := said(got); !slices.Equal(g, want) {
		t.Errorf("%s:\n got %q\nwant %q", what, g, want)
	}
}

// dependencies is what the panel added on a server's list, by title.
func dependencies(spec *avsysv1.MinecraftServerSpec) []string {
	out := []string{}
	for _, m := range spec.Mods {
		if m.Dependency {
			out = append(out, m.Title)
		}
	}
	return out
}

// A dry run of a change says what the change then does, and changes
// nothing: a mod added, another version picked that needs more, and one
// that needs less.
func TestDryRunIsWhatTheChangeDoes(t *testing.T) {
	p := newPanel(t)
	m := harpyModrinth(t, p)
	m.version(t, "PKINS", "vKINS0", "1.21.1", "fabric", "kinswathe")
	makeHarpy(t, p, "")
	path := "/orgs/alpha/servers/harpy"
	add := `{"spec":{"mods":[{"source":"modrinth","kind":"mod","project":"kinswathe","version":"vKINS"}]}}`

	plan := planned(t, p, "PATCH", path+"?dryRun=true", add)
	wantSaid(t, "adds", plan.Adds, "Wathe (needed by Kinswathe)", "Ratatouille (needed by Wathe)")
	wantSaid(t, "has", plan.Has)
	wantSaid(t, "removes", plan.Removes)
	wantListing(t, "after the dry run", &p.serverOf("harpy").Spec)
	if code, msg := p.do("owner", "PATCH", path, add); code != 200 {
		t.Fatalf("added: %d %s", code, msg)
	}
	if got := dependencies(&p.serverOf("harpy").Spec); !slices.Equal(got, []string{"Wathe", "Ratatouille"}) {
		t.Errorf("added %q", got)
	}

	// Another version that needs nothing: what was added for it goes.
	// As the version picker sends it: the whole list, with one changed.
	list := p.serverOf("harpy").Spec.Mods
	list[0].Version, list[0].VersionName = "vKINS0", "vKINS0"
	raw, _ := json.Marshal(list)
	older := `{"spec":{"mods":` + string(raw) + `}}`
	plan = planned(t, p, "PATCH", path+"?dryRun=true", older)
	wantSaid(t, "adds, older", plan.Adds)
	wantSaid(t, "removes, older", plan.Removes, "Wathe", "Ratatouille")
	if code, msg := p.do("owner", "PATCH", path, older); code != 200 {
		t.Fatalf("older: %d %s", code, msg)
	}
	wantListing(t, "older", &p.serverOf("harpy").Spec, "kinswathe@vKINS0")

	// And back: one that needs Wathe brings it again.
	plan = planned(t, p, "PATCH", path+"?dryRun=true", add)
	wantSaid(t, "adds, newer", plan.Adds, "Wathe (needed by Kinswathe)", "Ratatouille (needed by Wathe)")

	// What it needs that is on the list already is said, and asks nothing.
	makeHarpyNamed(t, p, "has", `{"source":"modrinth","kind":"mod","project":"wathe","version":"vWATHE1"}`)
	plan = planned(t, p, "PATCH", "/orgs/alpha/servers/has?dryRun=true", `{"spec":{"mods":`+modsJSON(p, "has", `{"source":"modrinth","kind":"mod","project":"kinswathe","version":"vKINS"}`)+`}}`)
	wantSaid(t, "adds, has", plan.Adds)
	wantSaid(t, "has", plan.Has, "Wathe (needed by Kinswathe)")
}

// A dry run is refused as the change would be.
func TestDryRunRefusedAsTheChange(t *testing.T) {
	p := newPanel(t)
	m := harpyModrinth(t, p)
	makeHarpy(t, p, "")
	m.down = []string{"/v2/project/PWATHE"}
	if code, _ := p.do("owner", "PATCH", "/orgs/alpha/servers/harpy?dryRun=true", `{"spec":{"mods":[{"source":"modrinth","kind":"mod","project":"kinswathe"}]}}`); code != http.StatusBadGateway {
		t.Errorf("dry run while Modrinth is down: %d", code)
	}
	if code, _ := p.do("viewer", "PATCH", "/orgs/alpha/servers/harpy?dryRun=true", `{"spec":{"mods":[]}}`); code != http.StatusForbidden {
		t.Errorf("dry run by a viewer: %d", code)
	}
	if code, _ := p.do("owner", "PATCH", "/orgs/alpha/servers/harpy?dryRun=true", `{"notes":"x"}`); code != http.StatusBadRequest {
		t.Errorf("dry run of notes: %d", code)
	}
}

// A dry run of a new server says what it is made with, counting the files
// the form uploads after it is made: Harpy Express's own Wathe, uploaded,
// takes the place of the one Kinswathe needs, so only what that needs is
// added. Then made, and given the upload, it has just that.
func TestDryRunOfANewServer(t *testing.T) {
	p := newPanel(t)
	harpyModrinth(t, p)
	fork := jarOf(t, map[string]string{"fabric.mod.json": `{"id":"wathe","version":"1.4.1-1.21.1+wathez.1"}`})
	rec := p.send("owner", "POST", "/orgs/alpha/content/ids", fork)
	var ids struct{ Provides []string }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &ids) != nil || !slices.Equal(ids.Provides, []string{"wathe"}) {
		t.Fatalf("ids: %d %s", rec.Code, rec.Body)
	}
	if code, _ := p.do("viewer", "POST", "/orgs/alpha/content/ids", string(fork)); code != http.StatusForbidden {
		t.Errorf("a viewer read ids: %d", code)
	}
	mods := `{"source":"modrinth","kind":"mod","project":"kinswathe"}`
	body := strings.Replace(harpyServer, "%s", mods, 1)
	plan := planned(t, p, "POST", "/orgs/alpha/servers?dryRun=true", body)
	wantSaid(t, "adds", plan.Adds, "Wathe (needed by Kinswathe)", "Ratatouille (needed by Wathe)")
	if code, _ := p.do("owner", "GET", "/orgs/alpha/servers/harpy", ""); code != 404 {
		t.Fatalf("a dry run made the server: %d", code)
	}

	uploads := `,"uploads":[{"name":"wathe-fork.jar","kind":"mod","provides":["wathe"]}]}`
	plan = planned(t, p, "POST", "/orgs/alpha/servers?dryRun=true", strings.TrimSuffix(body, "}")+uploads)
	wantSaid(t, "adds with the upload", plan.Adds, "Ratatouille (needed by wathe-fork.jar)")
	wantSaid(t, "has with the upload", plan.Has, "wathe-fork.jar (needed by Kinswathe)")

	makeHarpy(t, p, mods)
	serverFilesFrom(t, p, "harpy", sftp.InMemHandler())
	if rec := p.send("owner", "PUT", "/orgs/alpha/servers/harpy/content?kind=mod&name=wathe-fork.jar", fork); rec.Code != 200 {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	if got := dependencies(&p.serverOf("harpy").Spec); !slices.Equal(got, []string{"Ratatouille"}) {
		t.Errorf("made with %q", got)
	}
}

// So is one of a copy that is given more content than its original.
func TestDryRunOfACopy(t *testing.T) {
	p := newPanel(t)
	harpyModrinth(t, p)
	p.srv.Backups.Restic = "true"
	makeHarpy(t, p, "")
	p.setPhase("alpha", "harpy", avsysv1.PhaseStopped)
	plan := planned(t, p, "POST", "/orgs/alpha/servers?dryRun=true", `{"name":"copy","fromServer":"harpy","spec":{"mods":[{"source":"modrinth","kind":"mod","project":"kinswathe"}]}}`)
	wantSaid(t, "adds", plan.Adds, "Wathe (needed by Kinswathe)", "Ratatouille (needed by Wathe)")
	if code, _ := p.do("owner", "GET", "/orgs/alpha/servers/copy", ""); code != 404 {
		t.Errorf("a dry run made the copy: %d", code)
	}
}

// What content added needs that is in the server's folders is said by
// name: a file that gives its mod ID, or that Modrinth knows as it.
func TestDryRunSaysWhatIsFound(t *testing.T) {
	p := newPanel(t)
	harpyModrinth(t, p)
	found := []FoundFile{{Path: "mods/w.jar", Kind: avsysv1.KindMod, Title: "Wathe (fork)", Provides: []string{"wathe"}}, {Path: "mods/rata.jar", Kind: avsysv1.KindMod, Project: "PRATA"}}
	for project, want := range map[string]string{"kinswathe": "Wathe (fork) (needed by Kinswathe)", "wathe": "rata.jar (needed by Wathe)"} {
		spec := &avsysv1.MinecraftServerSpec{Loader: avsysv1.LoaderFabric, Version: "1.21.1", DependenciesListed: true,
			Mods: []avsysv1.ContentRef{{Source: avsysv1.SourceModrinth, Kind: avsysv1.KindMod, Project: project}}}
		previous := &avsysv1.MinecraftServerSpec{DependenciesListed: true}
		r, _ := planning(httptest.NewRequest("PATCH", "/?dryRun=true", nil))
		if err := p.srv.resolveContent(r.Context(), spec, previous, found); err != nil {
			t.Fatal(err)
		}
		plan := planOf(spec, previous, notesOf(r.Context()))
		wantSaid(t, project+" has", plan.Has, want)
		wantSaid(t, project+" adds", plan.Adds)
	}
}
