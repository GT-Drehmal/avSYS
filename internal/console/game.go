package console

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Saving says whether a command, or a command it runs (what follows a
// "run"), switches the game's saving on or off or writes the world out.
// While the panel copies the world (HeldPath is there) those wait until it
// is done: the copy is only whole if nothing writes the world under it.
func Saving(line string) bool {
	first, prev := true, ""
	for _, w := range strings.Fields(strings.ToLower(line)) {
		if first || prev == "run" {
			switch strings.TrimPrefix(strings.TrimPrefix(w, "/"), "minecraft:") {
			case "save-on", "save-off", "save-all":
				return true
			}
		}
		first, prev = false, w
	}
	return false
}

// HeldPath is there while the panel holds the game's saves.
const HeldPath = "/tmp/avsys/saving-paused"

// Held says whether the panel holds the game's saves now.
func Held() bool {
	_, err := os.Stat(HeldPath)
	return err == nil
}

// HeldMessage is what is said of a command that has to wait.
const HeldMessage = "The world is being copied, which holds the game's saves until it is done. Try again once it has finished."

// Online is who is on: how many, of how many there can be, and their
// names, as far as the game lists them.
type Online struct {
	Count, Max int
	Names      []string
	// Version is the game's version as the server list shows it.
	Version string
}

// KnownPlayers are the players a server's files name: those who have
// played there, and those on its whitelist, its operators and those it has
// banned, as Players has them for completion. online is who is on now.
func KnownPlayers(dir string, online []string) Players {
	names := func(file string) []string {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			return nil
		}
		var entries []struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(data, &entries) != nil {
			return nil
		}
		out := []string{}
		for _, e := range entries {
			if e.Name != "" {
				out = append(out, e.Name)
			}
		}
		return out
	}
	return Players{
		Online:    online,
		Known:     names("usercache.json"),
		Whitelist: names("whitelist.json"),
		Ops:       names("ops.json"),
		Banned:    names("banned-players.json"),
	}
}
