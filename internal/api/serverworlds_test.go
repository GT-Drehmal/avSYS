package api

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
)

// worldsIn lists the worlds in files written to a folder here.
func worldsIn(t *testing.T, files map[string]string, main string) []serverWorld {
	t.Helper()
	root := t.TempDir()
	writeFiles(t, root, files)
	worlds, err := findWorlds(context.Background(), DirFiles(root), main)
	if err != nil {
		t.Fatal(err)
	}
	return worlds
}

func levelsOf(worlds []serverWorld) []string {
	var out []string
	for _, w := range worlds {
		out = append(out, w.Level)
	}
	return out
}

func worldNamed(t *testing.T, worlds []serverWorld, level string) serverWorld {
	t.Helper()
	for _, w := range worlds {
		if w.Level == level {
			return w
		}
	}
	t.Fatalf("no world %s among %v", level, levelsOf(worlds))
	return serverWorld{}
}

// A Paper server with Multiverse: its main world with the Nether and End
// Paper keeps beside it, maps of Multiverse's beside them, one with a Nether
// of its own, as worlds.yml (version 4) names and loads them. Folders that
// are not worlds, hidden ones and the panel's own are passed over.
func TestWorldsOfAMultiverseServer(t *testing.T) {
	played := time.Date(2026, 11, 2, 10, 30, 0, 0, time.UTC)
	dat := string(levelDat(t, "Lobby", "1.21.4", 99, false, played.UnixMilli()))
	worlds := worldsIn(t, map[string]string{
		"world/level.dat":                    dat,
		"world/region/r.0.0.mca":             strings.Repeat("r", 100),
		"world_nether/level.dat":             "nether",
		"world_nether/DIM-1/region/r.mca":    strings.Repeat("n", 50),
		"world_the_end/level.dat":            "end",
		"hub/level.dat":                      "hub",
		"hub_nether/level.dat":               "hub nether",
		"arena1/level.dat":                   "arena",
		"Arena2/level.dat":                   "arena",
		"sky_the_end/level.dat":              "an End with no world of its name: a world",
		"plugins/Multiverse-Core/config.yml": "x: 1",
		"plugins/Multiverse-Core/worlds.yml": `worlds:
  hub:
    ==: MVWorld
    alias: '&6Hub'
    environment: NORMAL
    autoLoad: 'true'
  hub_nether:
    ==: MVWorld
    environment: NETHER
  arena1:
    ==: MVWorld
    alias: Arena One
    environment: NORMAL
    autoLoad: false
  gone:
    ==: MVWorld
    alias: Not on disk
`,
		"logs/latest.log":         "not a world",
		".hidden/level.dat":       "hidden",
		".avsys/import/level.dat": "the panel's own",
		"lost+found/level.dat":    "the volume's own",
		"odd/level.dat/x":         "a folder named level.dat",
		"server.properties":       "level-name=world\n",
		"level.dat":               "at the top, not in a world",
		"maps/inner/level.dat":    "deeper than a server keeps its worlds",
	}, "world")
	if got := levelsOf(worlds); !slices.Equal(got, []string{"world", "arena1", "Arena2", "hub", "sky_the_end"}) {
		t.Fatalf("worlds: %v", got)
	}
	main := worlds[0]
	if !main.Main || !main.Exists || main.Name != "Lobby" || main.Seed != "99" || main.LastPlayed == nil || !main.LastPlayed.Equal(played) || !slices.Equal(main.With, []string{"world_nether", "world_the_end"}) {
		t.Errorf("the main world: %+v", main)
	}
	if want := int64(len(dat) + 100 + len("nether") + 50 + len("end")); main.Size == nil || *main.Size != want {
		t.Errorf("its size: %v, want %d", main.Size, want)
	}
	hub := worldNamed(t, worlds, "hub")
	if hub.Main || hub.Alias != "§6Hub" || hub.Environment != "normal" || hub.Loads == nil || !*hub.Loads || !slices.Equal(hub.With, []string{"hub_nether"}) {
		t.Errorf("hub: %+v", hub)
	}
	if hub.Size == nil || *hub.Size != int64(len("hub")+len("hub nether")) {
		t.Errorf("hub's size: %v", hub.Size)
	}
	arena := worldNamed(t, worlds, "arena1")
	if arena.Alias != "Arena One" || arena.Loads == nil || *arena.Loads {
		t.Errorf("arena1: %+v", arena)
	}
	// A level.dat that is no level.dat is still a world, of no name.
	if a := worldNamed(t, worlds, "Arena2"); !a.Exists || a.Name != "" || a.Alias != "" || a.Loads != nil {
		t.Errorf("Arena2: %+v", a)
	}
}

// A Fabric server that switches its main world between map folders: the one
// its settings name is the main one, and listed before the game has made it.
func TestWorldsOfAServerSwitchingMaps(t *testing.T) {
	worlds := worldsIn(t, map[string]string{
		"map_castle/level.dat":          "castle",
		"map_castle/DIM-1/region/r.mca": "a nether within, as Fabric keeps it",
		"map_ship/level.dat":            "ship",
		"world/level.dat":               "the first one",
		"mods/fabric-api.jar":           "a mod",
		"config/x.json":                 "{}",
		"map_train_nether/x":            "beside a map not made yet",
	}, "map_train")
	if got := levelsOf(worlds); !slices.Equal(got, []string{"map_train", "map_castle", "map_ship", "world"}) {
		t.Fatalf("worlds: %v", got)
	}
	if w := worlds[0]; !w.Main || w.Exists || w.Size != nil || !slices.Equal(w.With, []string{"map_train_nether"}) {
		t.Errorf("the main one, not made yet: %+v", w)
	}
	if w := worldNamed(t, worlds, "map_castle"); w.Main || !w.Exists || w.With != nil {
		t.Errorf("map_castle: %+v", w)
	}
	// An empty folder has none.
	if worlds := worldsIn(t, map[string]string{}, "world"); !slices.Equal(levelsOf(worlds), []string{"world"}) || worlds[0].Exists {
		t.Errorf("no files: %+v", worlds)
	}
}

// Multiverse 5 keeps its worlds at the top of worlds.yml, with auto-load.
func TestWorldsOfMultiverse5(t *testing.T) {
	worlds := worldsIn(t, map[string]string{
		"world/level.dat": "w",
		"lobby/level.dat": "l",
		"plugins/Multiverse-Core/worlds.yml": `lobby:
  alias: Lobby
  environment: normal
  auto-load: false
world:
  alias: ''
  auto-load: true
`,
	}, "world")
	if l := worldNamed(t, worlds, "lobby"); l.Alias != "Lobby" || l.Loads == nil || *l.Loads {
		t.Errorf("lobby: %+v", l)
	}
	if w := worlds[0]; w.Alias != "" || w.Loads == nil || !*w.Loads {
		t.Errorf("world: %+v", w)
	}
	// One that cannot be read says nothing.
	if worlds := worldsIn(t, map[string]string{"world/level.dat": "w", "plugins/Multiverse-Core/worlds.yml": "[not: a map"}, "world"); worlds[0].Loads != nil {
		t.Errorf("an unreadable worlds.yml: %+v", worlds[0])
	}
}

// The worlds are listed through the API, the main one as the server's
// settings name it; a viewer may see them.
func TestListAServersWorlds(t *testing.T) {
	p := newPanel(t)
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"world/level.dat": "w", "lobby/level.dat": "l", "server.properties": "level-name=world\n"})
	p.fileServer(root)
	list := func() []serverWorld {
		t.Helper()
		code, body := p.call("viewer", "GET", "/orgs/alpha/servers/world/worlds", "")
		if code != 200 {
			t.Fatalf("%d %v", code, body)
		}
		rec := p.send("viewer", "GET", "/orgs/alpha/servers/world/worlds", nil)
		var out []serverWorld
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := list(); len(got) != 2 || !got[0].Main || got[0].Level != "world" || got[1].Level != "lobby" {
		t.Errorf("worlds: %+v", got)
	}
	// Made the main one, it is listed so, before the game has opened it.
	mc := p.server("world")
	mc.Spec.Env = append(mc.Spec.Env, corev1.EnvVar{Name: "LEVEL", Value: "lobby"})
	if err := p.srv.Client.Update(context.Background(), mc); err != nil {
		t.Fatal(err)
	}
	if got := list(); got[0].Level != "lobby" || !got[0].Main || got[1].Main {
		t.Errorf("lobby made the main one: %+v", got)
	}
}

// Another world than the main one is downloaded by its folder, its Nether
// beside it within; a folder that is no world of the server's is not.
func TestDownloadAnotherWorld(t *testing.T) {
	p, _, _ := worldPanel(t, map[string]string{
		"server.properties":               "motd=hi\n",
		"world/level.dat":                 "the main one",
		"hub/level.dat":                   "the hub",
		"hub/region/r.0.0.mca":            "a region",
		"hub_nether/DIM-1/region/r.0.mca": "hub's nether",
	})
	srvURL := "/orgs/alpha/servers/world/world/archive?level=hub"
	rec := p.send("operator", "GET", srvURL, nil)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "Survival%20SMP%20hub%20world.zip") {
		t.Errorf("named %q", cd)
	}
	sameFiles(t, unzipped(t, rec.Body.Bytes()), map[string]string{
		"Survival SMP hub/level.dat":            "the hub",
		"Survival SMP hub/region/r.0.0.mca":     "a region",
		"Survival SMP hub/DIM-1/region/r.0.mca": "hub's nether",
	})
	for _, bad := range []string{"..", ".avsys", "a/b", "lost%2Bfound"} {
		if code, _ := p.do("operator", "GET", "/orgs/alpha/servers/world/world/archive?level="+bad, ""); code != 400 {
			t.Errorf("level=%s: %d", bad, code)
		}
	}
	if code, e := p.do("operator", "GET", "/orgs/alpha/servers/world/world/archive?level=nowhere", ""); code != 404 || e != "no_world" {
		t.Errorf("a world that is not there: %d %s", code, e)
	}
}

// A world goes only into a folder with a world, or with nothing, and not
// into the Nether or End of another.
func TestCheckWorldFolder(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"world/level.dat": "w",
		"hub/level.dat":   "h",
		"plugins/a.jar":   "a plugin",
		"eula.txt":        "eula=true",
		"lone_nether/x":   "a folder of its own",
		// A world of its own by a name a new world's End would take.
		"sky_the_end/level.dat": "s",
	})
	// Empty folders, one with a folder beside it where its Nether would go.
	for _, d := range []string{"empty", "bare", "bare_nether/stuff", "endless", "endless_the_end"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := DirFiles(root)
	for level, ok := range map[string]bool{"hub": true, "new": true, "empty": true, "bare": false, "endless": false, "plugins": false, "eula.txt": false, "world_nether": false, "hub_the_end": false, "lone_nether": false, "other_nether": true, "sky": false, "lone": false} {
		if err := checkWorldFolder(files, level); (err == nil) != ok {
			t.Errorf("%s: %v", level, err)
		}
	}
	for level, ok := range map[string]bool{"hub": true, "Map 1": true, ".hidden": false, ".avsys": false, "lost+found": false, "a/b": false, "..": false, "": false, strings.Repeat("x", 101): false} {
		if worldFolderName(level) != ok {
			t.Errorf("worldFolderName(%q) = %v", level, !ok)
		}
	}
}

// Asked for another world than the main one, an import says what is wrong
// with the request before it touches anything.
func TestImportNamesAWorld(t *testing.T) {
	p := newPanel(t)
	for q, want := range map[string]int{
		"world=true&level=hub":                 400, // not replace
		"world=true&replace=true&level=.avsys": 400,
		"world=true&replace=true&level=a%2Fb":  400,
		"world=new&replace=true&level=hub":     0, // the settings in the body, below
	} {
		if want == 0 {
			continue
		}
		if code, _ := p.do("admin", "PUT", "/orgs/alpha/servers/world/import?"+q, ""); code != want {
			t.Errorf("%s: %d, want %d", q, code, want)
		}
	}
	// Only the main world is made with settings.
	if code, _ := p.do("admin", "PUT", "/orgs/alpha/servers/world/import?world=new&replace=true&level=hub", `{"properties":{"level-seed":"1"}}`); code != 400 {
		t.Errorf("another world with settings: %d", code)
	}
}

// Deleting another world than the main one takes all of it away, its
// datapacks too, and its Nether beside it; the main world and the others
// stay as they are.
func TestDeleteAnotherWorld(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh is not installed")
	}
	data := filepath.Join(t.TempDir(), "data")
	writeFiles(t, data, map[string]string{
		"server.properties":     "level-seed=5\n",
		"world/level.dat":       "main",
		"world/datapacks/a.zip": "the server's",
		"hub/level.dat":         "hub",
		"hub/datapacks/b.zip":   "hub's",
		"hub_nether/DIM-1/x":    "hub's nether",
		"arena/level.dat":       "arena",
	})
	script := regexp.MustCompile(regexp.QuoteMeta(dataRoot)+`\b`).ReplaceAllString(newWorldScript, data)
	cmd := exec.Command("sh", "-c", script)
	cmd.Stdin = strings.NewReader("\n\n\nreplace\nhub\n\nwhole\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("script: %v: %s", err, out)
	}
	for _, gone := range []string{"hub", "hub_nether"} {
		if _, err := os.Stat(filepath.Join(data, gone)); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", gone, err)
		}
	}
	for path, want := range map[string]string{"world/level.dat": "main", "world/datapacks/a.zip": "the server's", "arena/level.dat": "arena", "server.properties": "level-seed=5\n"} {
		if got, err := os.ReadFile(filepath.Join(data, path)); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v", path, got, err)
		}
	}
}

// A world put in place of another than the main one goes into that one's
// folder, its Nether beside it as Paper keeps it, and leaves the main one.
func TestReplaceAnotherWorld(t *testing.T) {
	for _, tool := range []string{"bsdtar", "sh"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	root := t.TempDir()
	data := filepath.Join(root, "data")
	writeFiles(t, data, map[string]string{
		"world/level.dat":    "main",
		"hub/level.dat":      "old hub",
		"hub/region/old.mca": "old hub",
		"hub_nether/DIM-1/x": "old nether",
	})
	src := filepath.Join(root, "src")
	writeFiles(t, src, map[string]string{"Save/level.dat": "new hub", "Save/DIM-1/region/r.mca": "new nether"})
	if err := os.MkdirAll(filepath.Join(data, ".avsys"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("bsdtar", "-cf", filepath.Join(data, ".avsys", "import.archive"), "-C", src, "Save").CombinedOutput(); err != nil {
		t.Fatalf("bsdtar: %v: %s", err, out)
	}
	script := regexp.MustCompile(regexp.QuoteMeta(dataRoot)+`\b`).ReplaceAllString(worldScript, data)
	cmd := exec.Command("sh", "-c", script)
	cmd.Stdin = strings.NewReader("Save\nsplit\n\nreplace\nhub\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("script: %v: %s", err, out)
	}
	for path, want := range map[string]string{"world/level.dat": "main", "hub/level.dat": "new hub", "hub_nether/DIM-1/region/r.mca": "new nether"} {
		if got, err := os.ReadFile(filepath.Join(data, path)); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v", path, got, err)
		}
	}
	for _, gone := range []string{"hub/region/old.mca", "hub_nether/DIM-1/x"} {
		if _, err := os.Stat(filepath.Join(data, gone)); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", gone, err)
		}
	}
}

// Where a world came from stays with that world as another becomes the
// main one: the origin then names its folder.
func TestMainWorldChangedKeepsTheOrigin(t *testing.T) {
	p := newPanel(t)
	mc := p.server("world")
	mc.Spec.WorldOrigin = &avsysv1.WorldOrigin{Kind: avsysv1.WorldLibrary, Library: &avsysv1.WorldRef{ID: "w1", Name: "Drehmal"}, Time: metav1.Now()}
	if err := p.srv.Client.Update(context.Background(), mc); err != nil {
		t.Fatal(err)
	}
	if code, body := p.call("admin", "PATCH", "/orgs/alpha/servers/world", `{"spec":{"env":[{"name":"LEVEL","value":"lobby"}]}}`); code != 200 {
		t.Fatalf("%d %v", code, body)
	}
	if o := p.server("world").Spec.WorldOrigin; o == nil || o.Level != "world" || o.Kind != avsysv1.WorldLibrary {
		t.Errorf("after lobby became the main one: %+v", o)
	}
	// Back again, it still names its folder, which is the main one again.
	if code, body := p.call("admin", "PATCH", "/orgs/alpha/servers/world", `{"spec":{"env":[]}}`); code != 200 {
		t.Fatalf("%d %v", code, body)
	}
	if o := p.server("world").Spec.WorldOrigin; o == nil || o.Level != "world" {
		t.Errorf("after world became the main one again: %+v", o)
	}
	// A request does not set it.
	if code, _ := p.call("admin", "PATCH", "/orgs/alpha/servers/world", `{"spec":{"worldOrigin":{"kind":"new","level":"x"}}}`); code != 200 {
		t.Fatal(code)
	}
	if o := p.server("world").Spec.WorldOrigin; o == nil || o.Level != "world" || o.Kind != avsysv1.WorldLibrary {
		t.Errorf("set by a request: %+v", o)
	}
}

// A snapshot's main world is the one its record names, else the one its
// server.properties does: a modpack's, whose settings leave it to the image.
func TestSnapshotMainWorld(t *testing.T) {
	props := func(s string) func() []byte { return func() []byte { return []byte(s) } }
	none := func() []byte { return nil }
	named := &avsysv1.MinecraftServerSpec{Env: []corev1.EnvVar{{Name: "LEVEL", Value: "hub"}}}
	modpack := &avsysv1.MinecraftServerSpec{Env: []corev1.EnvVar{{Name: "CF_SET_LEVEL_FROM", Value: "WORLD_FILE"}}}
	for _, c := range []struct {
		spec  *avsysv1.MinecraftServerSpec
		props func() []byte
		want  string
	}{
		{named, props("level-name=other"), "hub"},
		{modpack, props("motd=x\nlevel-name=Skyblock\n"), "Skyblock"},
		{modpack, none, "world"},
		{nil, props("level-name=../x"), "world"},
		{&avsysv1.MinecraftServerSpec{}, none, "world"},
	} {
		if got := snapshotMain(c.spec, c.props); got != c.want {
			t.Errorf("snapshotMain = %q, want %q", got, c.want)
		}
	}
}
