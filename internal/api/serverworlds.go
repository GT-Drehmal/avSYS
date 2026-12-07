package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"sigs.k8s.io/yaml"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// A server may keep several worlds side by side in its folder: maps that
// Multiverse loads on Paper, or folders a server switches between by its
// main world's name (level-name). Each is a folder with a level.dat in it.
// The main world is the one the server's settings name, which the game
// opens as it starts; the Nether and the End that Paper keeps beside a world
// (world_nether, world_the_end) belong to it, and are listed, downloaded,
// saved, replaced and deleted with it. Multiverse's worlds.yml, where there
// is one, adds what it calls each world and whether it loads it.

// serverWorld is one of the worlds in a server's folder.
type serverWorld struct {
	worldFacts
	// Main is the server's main world: the one its settings name.
	Main bool `json:"main"`
	// With are the folders kept beside it as part of it: its Nether and
	// End, where Paper keeps them apart.
	With []string `json:"with,omitempty"`
	// Alias, Environment and Loads are as Multiverse's worlds.yml has
	// them: the name it shows, normal, nether or the_end, and whether it
	// loads the world as the server starts.
	Alias       string `json:"alias,omitempty"`
	Environment string `json:"environment,omitempty"`
	Loads       *bool  `json:"loads,omitempty"`
}

// multiverseWorlds is where Multiverse-Core keeps its worlds' settings.
const multiverseWorlds = pluginsDir + "/Multiverse-Core/worlds.yml"

// worldsBudget is how long counting the sizes of a server's worlds may take
// in all: those not counted by then have none.
var worldsBudget = 15 * time.Second

// mainLevel is a server's main world's folder: as its settings name it,
// else as its server.properties does, else the game's own.
func mainLevel(files ServerFiles, spec *avsysv1.MinecraftServerSpec) string {
	if level := levelOf(spec); level != "" {
		return level
	}
	if level := propertiesLevel(files); level != "" {
		return level
	}
	return "world"
}

// findWorlds lists the worlds in a server's folder, main first and the rest
// by name: each folder with a level.dat, but for the Nether and End beside
// one, which go with it. The main world is listed whether or not the game has
// made it yet. Hidden folders, the panel's own and links are passed over.
func findWorlds(ctx context.Context, files ServerFiles, main string) ([]serverWorld, error) {
	entries, err := files.ReadDir(dataRoot)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var folders, worlds []string
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || !worldFolderName(name) {
			continue
		}
		folders = append(folders, name)
		if info, err := files.Stat(path.Join(dataRoot, name, "level.dat")); err == nil && info.Mode().IsRegular() {
			worlds = append(worlds, name)
		}
	}
	listed, with := groupWorlds(folders, worlds, main)
	mv := readMultiverse(files)
	ctx, cancel := context.WithTimeout(ctx, worldsBudget)
	defer cancel()
	out := make([]serverWorld, 0, len(listed))
	for _, level := range listed {
		w := serverWorld{worldFacts: worldFacts{Level: level}, Main: level == main, With: with[level]}
		if f, err := files.Open(path.Join(dataRoot, level, "level.dat")); err == nil {
			w.Exists = true
			info, rerr := readLevelDat(io.LimitReader(f, 32<<20))
			f.Close()
			if rerr == nil {
				w.Name, w.Seed, w.Version, w.LastPlayed = info.Name, info.Seed, info.Version, info.LastPlayed
			}
		}
		if w.Exists {
			roots := append([]string{"/" + level}, prefixed(w.With)...)
			if size, ok := folderSize(ctx, files, roots); ok {
				w.Size = &size
			}
		}
		if m, ok := mv[level]; ok {
			w.Alias, w.Environment, w.Loads = m.alias, m.environment, m.loads
		}
		out = append(out, w)
	}
	return out, nil
}

// groupWorlds puts the folders of a server's that are worlds (those with a
// level.dat) in order, main first and the rest by name, the main one whether
// or not it is there yet; and gives each the folders of its Nether and End
// beside it, which are part of it, those of the main one not made yet too.
func groupWorlds(folders, worlds []string, main string) (listed []string, with map[string][]string) {
	if !slices.Contains(worlds, main) {
		worlds = append(slices.Clip(worlds), main)
	}
	isWorld := map[string]bool{}
	for _, w := range worlds {
		isWorld[w] = true
	}
	with = map[string][]string{}
	for _, w := range worlds {
		if base, ok := attachedTo(w); ok && isWorld[base] {
			with[base] = append(with[base], w)
			continue
		}
		listed = append(listed, w)
	}
	for _, name := range folders {
		if base, ok := attachedTo(name); ok && isWorld[base] && !isWorld[name] {
			with[base] = append(with[base], name)
		}
	}
	for _, w := range with {
		slices.Sort(w)
	}
	slices.SortFunc(listed, func(a, b string) int {
		switch {
		case a == main:
			return -1
		case b == main:
			return 1
		}
		return strings.Compare(strings.ToLower(a), strings.ToLower(b))
	})
	return listed, with
}

// attachedTo is the world a folder of a Nether or an End beside it is
// part of, by its name: world for world_nether and world_the_end.
func attachedTo(folder string) (string, bool) {
	for _, suffix := range []string{"_nether", "_the_end"} {
		if base, ok := strings.CutSuffix(folder, suffix); ok && base != "" {
			return base, true
		}
	}
	return "", false
}

func prefixed(folders []string) []string {
	out := make([]string, 0, len(folders))
	for _, f := range folders {
		out = append(out, "/"+f)
	}
	return out
}

// multiverseWorld is what Multiverse says of one of its worlds.
type multiverseWorld struct {
	alias, environment string
	loads              *bool
}

// mvColour is one of the colour and style codes Multiverse takes in a
// world's alias, written with &.
var mvColour = regexp.MustCompile(`&([0-9a-fk-orA-FK-OR])`)

// readMultiverse reads Multiverse-Core's worlds.yml, by world folder: as
// version 4 keeps it, under worlds: with autoLoad, or as version 5 does, at
// the top with auto-load. Nothing where there is none, or it cannot be read.
func readMultiverse(files ServerFiles) map[string]multiverseWorld {
	raw, err := readSmall(files, path.Join(dataRoot, multiverseWorlds))
	if err != nil {
		return nil
	}
	return parseMultiverse(raw)
}

// parseMultiverse reads a worlds.yml (readMultiverse).
func parseMultiverse(raw []byte) map[string]multiverseWorld {
	var top map[string]any
	if yaml.Unmarshal(raw, &top) != nil {
		return nil
	}
	worlds := top
	if inner, ok := top["worlds"].(map[string]any); ok {
		worlds = inner
	}
	out := map[string]multiverseWorld{}
	for name, v := range worlds {
		m, ok := v.(map[string]any)
		if !ok || !plainName(name) {
			continue
		}
		var w multiverseWorld
		if alias, ok := m["alias"].(string); ok {
			w.alias = mvColour.ReplaceAllString(strings.TrimSpace(alias), "§$1")
		}
		if env, ok := m["environment"].(string); ok {
			w.environment = strings.ToLower(strings.TrimSpace(env))
		}
		for _, key := range []string{"autoLoad", "auto-load"} {
			switch v := m[key].(type) {
			case bool:
				w.loads = &v
			case string:
				b := strings.EqualFold(strings.TrimSpace(v), "true")
				w.loads = &b
			}
		}
		out[name] = w
	}
	return out
}

// serverFiles reaches a server's files to read, waiting for its workspace
// if it must.
func (s *Server) serverFiles(ctx context.Context, namespace, name string) (ServerFiles, error) {
	if s.ContentFiles != nil {
		return s.ContentFiles(ctx, namespace, name)
	}
	sc, err := s.workspaces.get(ctx, namespace, name)
	if err != nil {
		return nil, err
	}
	return sftpFiles{sc}, nil
}

// listServerWorlds lists the worlds in a server's folder (findWorlds).
func (s *Server) listServerWorlds(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, mc, err := s.server(r, u, store.RoleViewer)
	if err != nil {
		return err
	}
	// Files a restore, copy or import is putting in are not read.
	if restoreUnfinished(mc) || importUnfinished(mc) {
		return &Error{Status: http.StatusConflict, Code: "busy", Message: "The server's files are being put in."}
	}
	files, err := s.serverFiles(r.Context(), a.Namespace, mc.Name)
	if err != nil {
		return s.unreachable(mc.Name, err)
	}
	worlds, err := findWorlds(r.Context(), files, mainLevel(files, &mc.Spec))
	if err != nil {
		return fileError(err)
	}
	writeJSON(w, http.StatusOK, worlds)
	return nil
}

// levelAsked is the world a request names by ?level=, its folder: "" where
// it names none, for the main world.
func levelAsked(r *http.Request) (string, error) {
	level := strings.TrimSpace(r.URL.Query().Get("level"))
	if level == "" {
		return "", nil
	}
	if !worldFolderName(level) {
		return "", errBadRequest("%q is not a folder a world can be in.", level)
	}
	return level, nil
}

// worldFolderName is whether a world can be kept in a folder of this name in
// a server's folder: a plain name, not hidden, and none of the panel's own.
func worldFolderName(level string) bool {
	return plainName(level) && !strings.HasPrefix(level, ".") && !slices.Contains(kept, level) &&
		len(level) <= 100 && !strings.ContainsAny(level, "\r\n\t")
}

// errNotAWorld is a folder asked to take a world that has something else.
func errNotAWorld(level string) error {
	return &Error{Status: http.StatusConflict, Code: "not_a_world", Message: "The folder " + level + " has other files in it, not a world."}
}

// checkWorldFolder is whether a world can go in this folder of a server's:
// one with a world, or nothing, there now; and not the Nether or End beside
// another world.
func checkWorldFolder(files ServerFiles, level string) error {
	if base, ok := attachedTo(level); ok {
		if info, err := files.Stat(path.Join(dataRoot, base, "level.dat")); err == nil && info.Mode().IsRegular() {
			return &Error{Status: http.StatusConflict, Code: "not_a_world", Message: "The folder " + level + " is part of the world " + base + "."}
		}
	}
	dir := path.Join(dataRoot, level)
	info, err := files.Stat(dir)
	if err == nil {
		if !info.IsDir() {
			return errNotAWorld(level)
		}
		// A world's own Nether and End are replaced with it.
		if _, err := files.Stat(path.Join(dir, "level.dat")); err == nil {
			return nil
		}
		entries, err := files.ReadDir(dir)
		if err != nil {
			return err
		}
		if len(entries) > 0 {
			return errNotAWorld(level)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// A new world, in a folder that is empty or not there, has its Nether
	// and End put beside it in place of what is there: not another world
	// kept there, nor anything else.
	for _, beside := range []string{level + "_nether", level + "_the_end"} {
		if _, err := files.Stat(path.Join(dataRoot, beside)); err == nil {
			return &Error{Status: http.StatusConflict, Code: "not_a_world", Message: "The folder " + beside + " is in the way of a world in " + level + "."}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// listSnapshotWorlds lists the worlds in a snapshot's files, as
// listServerWorlds does a server's: each with its size, and when its
// level.dat was last written (lastPlayed), from the snapshot's list of its
// files, none of which is read but Multiverse's worlds.yml. The main one is
// the one the snapshot's record of the server names, else its
// server.properties.
func (s *Server) listSnapshotWorlds(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, err := s.org(r, u, store.RoleViewer)
	if err != nil {
		return err
	}
	if !s.Backups.Available() {
		return errNoBackups
	}
	ctx, org := r.Context(), a.Org.Slug
	snap, err := s.Backups.Get(ctx, org, r.PathValue("id"))
	if err != nil {
		return snapshotError(err)
	}
	var spec *avsysv1.MinecraftServerSpec
	if record, err := s.recordOf(ctx, org, snap.ID); err == nil {
		spec = &record.Spec
	}
	main := snapshotMain(spec, func() []byte {
		raw, _ := s.Backups.File(ctx, org, snap.ID, path.Join(dataRoot, "server.properties"), 1<<20)
		return raw
	})
	top, err := s.Backups.Entries(ctx, org, snap.ID, dataRoot)
	if err != nil {
		return snapshotError(err)
	}
	var folders, dirs []string
	for _, e := range top {
		if e.Dir && worldFolderName(e.Name) {
			folders = append(folders, e.Name)
			dirs = append(dirs, path.Join(dataRoot, e.Name))
		}
	}
	inner, err := s.Backups.Entries(ctx, org, snap.ID, dirs...)
	if err != nil {
		return snapshotError(err)
	}
	var worlds []string
	saved := map[string]time.Time{}
	for _, e := range inner {
		if e.Name == "level.dat" && !e.Dir {
			folder := path.Base(path.Dir(e.Path))
			worlds = append(worlds, folder)
			saved[folder] = e.Modified
		}
	}
	listed, with := groupWorlds(folders, worlds, main)
	var counted []string
	for _, level := range listed {
		for _, f := range append([]string{level}, with[level]...) {
			counted = append(counted, path.Join(dataRoot, f))
		}
	}
	sizes, err := s.Backups.Sizes(ctx, org, snap.ID, counted...)
	if err != nil {
		return snapshotError(err)
	}
	var mv map[string]multiverseWorld
	if raw, err := s.Backups.File(ctx, org, snap.ID, path.Join(dataRoot, multiverseWorlds), 1<<20); err == nil && raw != nil {
		mv = parseMultiverse(raw)
	}
	out := make([]serverWorld, 0, len(listed))
	for _, level := range listed {
		sw := serverWorld{worldFacts: worldFacts{Level: level}, Main: level == main, With: with[level]}
		if t, ok := saved[level]; ok {
			sw.Exists = true
			if !t.IsZero() {
				t := t.UTC()
				sw.LastPlayed = &t
			}
			var size int64
			for _, f := range append([]string{level}, sw.With...) {
				size += sizes[path.Join(dataRoot, f)]
			}
			sw.Size = &size
		}
		if m, ok := mv[level]; ok {
			sw.Alias, sw.Environment, sw.Loads = m.alias, m.environment, m.loads
		}
		out = append(out, sw)
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// snapshotMain is a snapshot's main world's folder, as for a server
// (mainLevel): as its record of the server's settings names it, else as its
// server.properties does, else the game's own.
func snapshotMain(spec *avsysv1.MinecraftServerSpec, properties func() []byte) string {
	main := ""
	if spec != nil {
		main = levelOf(spec)
	}
	if main == "" {
		if raw := properties(); raw != nil {
			main = levelNamed(bytes.NewReader(raw))
		}
	}
	if main == "" || !worldFolderName(main) {
		return "world"
	}
	return main
}
