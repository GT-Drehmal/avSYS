package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/GT-Drehmal/avSYS/internal/api"
)

// Servers whose name starts with "bingo" have files of their own here, as
// a server moved in from elsewhere has: mods put in their folder by hand,
// some of which Modrinth knows by their hash (see tests/upstream), and
// datapacks in its world. The panel finds them there as it would in a
// server's workspace, and can remove them. Every other server's files
// cannot be reached, as there is no cluster.
//
// Servers whose name starts with "maps" keep several worlds: a Paper
// server's main world with its Nether and End beside it, and maps that
// Multiverse names; or, named "mapsfabric", map folders a Fabric server
// switches between (see seedMaps).
func looseFiles(dir string) func(ctx context.Context, namespace, name string) (api.ServerFiles, error) {
	var seeded sync.Map
	return func(_ context.Context, namespace, name string) (api.ServerFiles, error) {
		seed := seedLoose
		switch {
		case strings.HasPrefix(name, "bingo"):
		case strings.HasPrefix(name, "maps"):
			seed = func(root string) error { return seedMaps(root, strings.HasPrefix(name, "mapsfabric")) }
		default:
			return nil, errors.New("nothing runs here: this panel has no cluster behind it")
		}
		root := filepath.Join(dir, "files", namespace, name)
		once, _ := seeded.LoadOrStore(root, &sync.Once{})
		var err error
		once.(*sync.Once).Do(func() { err = seed(root) })
		if err != nil {
			return nil, err
		}
		return api.DirFiles(root), nil
	}
}

// seedMaps gives a server several worlds, each with a level.dat that says
// what it is called, the version it was last opened in and when it was
// last played.
func seedMaps(root string, fabric bool) error {
	now := time.Now()
	files := map[string]string{}
	world := func(folder, name, version string, played time.Duration, region int) {
		files[folder+"/level.dat"] = levelDat(name, version, now.Add(-played))
		files[folder+"/region/r.0.0.mca"] = strings.Repeat("r", region)
	}
	if fabric {
		world("world", "Lobby", "1.21.4", 2*time.Hour, 40_000)
		world("map_castle", "Castle", "1.21.4", 3*24*time.Hour, 900_000)
		world("map_ship", "§bThe Ship", "1.21.1", 30*24*time.Hour, 1_500_000)
		world("map_train", "Harpy Express", "1.21.4", 10*24*time.Hour, 2_200_000)
		files["mods/fabric-api.jar"] = "a mod"
		files["server.properties"] = "motd=Murder Mystery\n"
	} else {
		world("world", "world", "1.21.4", time.Hour, 5_000_000)
		files["world_nether/level.dat"] = levelDat("world", "1.21.4", now.Add(-time.Hour))
		files["world_nether/DIM-1/region/r.0.0.mca"] = strings.Repeat("n", 800_000)
		files["world_the_end/level.dat"] = levelDat("world", "1.21.4", now.Add(-time.Hour))
		world("hub", "hub", "1.21.4", time.Hour, 300_000)
		world("arena_lava", "arena_lava", "1.21.4", 5*24*time.Hour, 600_000)
		world("arena_sky", "arena_sky", "1.21.1", 40*24*time.Hour, 450_000)
		for i, arena := range []string{"arena_desert", "arena_ice", "arena_jungle"} {
			world(arena, arena, "1.21.4", time.Duration(i+6)*24*time.Hour, 200_000+i*50_000)
		}
		files["plugins/Multiverse-Core.jar"] = "a plugin"
		files["plugins/Multiverse-Core/worlds.yml"] = `worlds:
  world:
    ==: MVWorld
    environment: NORMAL
  hub:
    ==: MVWorld
    alias: '&6Hub'
    environment: NORMAL
    autoLoad: 'true'
  arena_lava:
    ==: MVWorld
    alias: Lava Rising
    environment: NORMAL
    autoLoad: 'true'
  arena_sky:
    ==: MVWorld
    alias: Sky Wars
    environment: NORMAL
    autoLoad: 'false'
`
		files["server.properties"] = "motd=Event server\nlevel-name=world\n"
	}
	return writeAll(root, files)
}

// levelDat is a level.dat as the game writes it, gzipped NBT, with what the
// panel reads of it.
func levelDat(name, version string, played time.Time) string {
	var b bytes.Buffer
	tag := func(t byte, name string) {
		b.WriteByte(t)
		_ = binary.Write(&b, binary.BigEndian, uint16(len(name)))
		b.WriteString(name)
	}
	str := func(name, v string) {
		tag(8, name)
		_ = binary.Write(&b, binary.BigEndian, uint16(len(v)))
		b.WriteString(v)
	}
	tag(10, "")
	tag(10, "Data")
	str("LevelName", name)
	tag(4, "LastPlayed")
	_ = binary.Write(&b, binary.BigEndian, played.UnixMilli())
	tag(10, "Version")
	str("Name", version)
	b.WriteByte(0)
	tag(10, "WorldGenSettings")
	tag(4, "seed")
	_ = binary.Write(&b, binary.BigEndian, int64(len(name))*7919)
	b.WriteByte(0)
	b.WriteByte(0)
	b.WriteByte(0)
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	_, _ = z.Write(b.Bytes())
	_ = z.Close()
	return out.String()
}

func writeAll(root string, files map[string]string) error {
	for name, body := range files {
		full := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func seedLoose(root string) error {
	icon := func(r, g, b uint8) string {
		img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
		for y := range 16 {
			for x := range 16 {
				shade := uint8((x + y) * 4)
				img.Set(x, y, color.NRGBA{R: r + shade/4, G: g + shade/4, B: b, A: 255})
			}
		}
		var buf bytes.Buffer
		_ = png.Encode(&buf, img)
		return buf.String()
	}
	files := map[string]string{
		// Modrinth has these, by their hash.
		"mods/bingo-2.9.6+mc1.20.1.jar":           "bingo 2.9.6 jar",
		"mods/fabric-api-0.92.2+1.20.1.jar":       "fabric api 0.92.2 jar",
		"mods/lithium-fabric-mc1.20.1-0.11.2.jar": "lithium 0.11.2 jar",
		// These say what they are.
		"mods/WI-Zoom-1.5-MC1.20.1.jar": zipOf(map[string]string{
			"fabric.mod.json":         `{"schemaVersion":1,"id":"wi_zoom","name":"WI Zoom","version":"1.5-MC1.20.1","icon":"assets/wi_zoom/icon.png"}`,
			"assets/wi_zoom/icon.png": icon(40, 120, 200),
		}),
		"mods/animatica-0.6+1.20.jar": zipOf(map[string]string{
			"fabric.mod.json": `{"schemaVersion":1,"id":"animatica","name":"Animatica","version":"0.6+1.20"}`,
		}),
		// And this, nothing: it is known by its name.
		"mods/c2me-fabric-mc1.20.1-0.2.0.jar": "not a jar that can be read",
		"world/datapacks/bern.zip": zipOf(map[string]string{
			"pack.mcmeta": `{"pack":{"pack_format":15,"description":"Bern's trades"}}`,
			"pack.png":    icon(200, 120, 40),
		}),
		"world/datapacks/hi_drehmal.zip": zipOf(map[string]string{"pack.mcmeta": `{"pack":{"pack_format":15,"description":{"text":"Hi, Drehmal"}}}`}),
		"world/level.dat":                "level",
		"server.properties":              "motd=Drehmal Bingo\n",
	}
	return writeAll(root, files)
}

func zipOf(files map[string]string) string {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(body))
	}
	_ = zw.Close()
	return buf.String()
}
