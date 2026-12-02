package api

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/GT-Drehmal/avSYS/internal/store"
)

// An organization's defaults for new servers are kept as they were given,
// tidied as a server's settings are, and read back the same; {} is the
// panel's own again. Each organization has its own.
func TestServerDefaultsSavedAndReadBack(t *testing.T) {
	p := newPanel(t)
	if code, got := p.call("admin", "GET", "/orgs/alpha/server-defaults", ""); code != http.StatusOK || len(got) != 0 {
		t.Fatalf("none yet: %d %v", code, got)
	}
	body := `{"loader":"fabric","version":"1.21.4","memory":"6144Mi","storage":"20Gi","node":"pc","aikarFlags":false,"extraFlags":"-XX:+AlwaysPreTouch   -Dfoo=bar",
		"properties":{"motd":" Club server ","gamemode":"creative","difficulty":"hard","view-distance":"12","simulation-distance":"8","spawn-protection":"0","pvp":""},
		"join":"operator","enforceWhitelist":false,"autoOp":"admin","expose":"NodePort","sleep":true,"idleMinutes":30}`
	code, saved := p.call("admin", "PUT", "/orgs/alpha/server-defaults", body)
	if code != http.StatusOK {
		t.Fatalf("saved: %d %v", code, saved)
	}
	want := map[string]any{
		"loader": "fabric", "version": "1.21.4", "memory": "6144Mi", "storage": "20480Mi", "node": "pc", "aikarFlags": false,
		"extraFlags": "-XX:+AlwaysPreTouch\n-Dfoo=bar",
		"properties": map[string]any{"motd": "Club server", "gamemode": "creative", "difficulty": "hard", "view-distance": "12", "simulation-distance": "8", "spawn-protection": "0"},
		"join":       "operator", "enforceWhitelist": false, "autoOp": "admin", "expose": "NodePort", "sleep": true, "idleMinutes": float64(30),
	}
	if !reflect.DeepEqual(saved, want) {
		t.Errorf("saved as\n%v\nwant\n%v", saved, want)
	}
	if _, got := p.call("owner", "GET", "/orgs/alpha/server-defaults", ""); !reflect.DeepEqual(got, want) {
		t.Errorf("read back as\n%v", got)
	}
	// Another organization's are its own.
	if _, got := p.call("outsider", "GET", "/orgs/beta/server-defaults", ""); len(got) != 0 {
		t.Errorf("beta has %v", got)
	}
	// Kept in whole MiB, whatever unit they were given in: the form reads
	// them back.
	if _, got := p.call("admin", "PUT", "/orgs/alpha/server-defaults", `{"storage":"1Ti","memory":"1.5G"}`); got["storage"] != "1048576Mi" || got["memory"] != "1431Mi" {
		t.Errorf("in MiB: %v", got)
	}
	if code, got := p.call("admin", "PUT", "/orgs/alpha/server-defaults", `{}`); code != http.StatusOK || len(got) != 0 {
		t.Errorf("cleared: %d %v", code, got)
	}
	if raw, _ := p.srv.Store.ServerDefaults(context.Background(), p.orgID("alpha")); raw != "" {
		t.Errorf("kept after clearing: %q", raw)
	}
}

// Defaults are held to what the New server form takes, and said plainly.
func TestServerDefaultsChecked(t *testing.T) {
	p := newPanel(t)
	for _, c := range []struct{ body, says string }{
		{`{"loader":"spigot"}`, "not a server type"},
		{`{"version":"1.21; rm"}`, "not a game version"},
		{`{"memory":"256Mi"}`, "at least 512Mi"},
		{`{"memory":"lots"}`, "not an amount of memory"},
		{`{"storage":"512Mi"}`, "at least 1Gi"},
		{`{"node":"Not A Node"}`, "not a node"},
		{`{"extraFlags":"-Xmx8G"}`, "Change Memory instead"},
		{`{"extraFlags":"-XX:+UseZGC"}`, "Aikar"},
		{`{"properties":{"gamemode":"god"}}`, "not a game mode"},
		{`{"properties":{"difficulty":"impossible"}}`, "not a difficulty"},
		{`{"properties":{"view-distance":"40"}}`, "View distance"},
		{`{"properties":{"simulation-distance":"2"}}`, "Simulation distance"},
		{`{"properties":{"max-players":"0"}}`, "player limit"},
		{`{"properties":{"pvp":"maybe"}}`, "PvP"},
		{`{"properties":{"white-list":"true"}}`, "who can join"},
		{`{"properties":{"motd":"two\nlines"}}`, "single line"},
		{`{"properties":{"bad name":"x"}}`, "not a server.properties name"},
		{`{"join":"friends"}`, "Who can join"},
		{`{"autoOp":"viewer"}`, "Operators in game"},
		{`{"expose":"Tunnel"}`, "connection"},
		{`{"idleMinutes":-1}`, "minutes"},
		{`{"colour":"red"}`, "Malformed"},
	} {
		code, got := p.call("admin", "PUT", "/orgs/alpha/server-defaults", c.body)
		if code != http.StatusBadRequest || !strings.Contains(strings.ToLower(got["message"].(string)), strings.ToLower(c.says)) {
			t.Errorf("%s: %d %v", c.body, code, got["message"])
		}
	}
	if raw, _ := p.srv.Store.ServerDefaults(context.Background(), p.orgID("alpha")); raw != "" {
		t.Errorf("kept though refused: %q", raw)
	}
}

// Saved lists in the defaults are the organization's own: one it does not
// have is left out, and one deleted since is gone from them.
func TestServerDefaultsKeepTheirSavedLists(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()
	list := &store.PlayerList{OrgID: p.orgID("alpha"), Name: "Regulars", CreatedBy: p.users["admin"].ID}
	if err := p.srv.Store.CreatePlayerList(ctx, list); err != nil {
		t.Fatal(err)
	}
	code, got := p.call("admin", "PUT", "/orgs/alpha/server-defaults", `{"whitelistLists":["`+list.ID+`","nope","`+list.ID+`"],"opLists":["nope"]}`)
	if code != http.StatusOK || !reflect.DeepEqual(got, map[string]any{"whitelistLists": []any{list.ID}}) {
		t.Fatalf("saved: %d %v", code, got)
	}
	if err := p.srv.Store.DeletePlayerList(ctx, list.OrgID, list.ID); err != nil {
		t.Fatal(err)
	}
	if _, got := p.call("admin", "GET", "/orgs/alpha/server-defaults", ""); len(got) != 0 {
		t.Errorf("a deleted list is still in them: %v", got)
	}
}

// Defaults are only for the form to start with: setting them changes no
// server there is, and a server made through the API without them takes the
// panel's own.
func TestServerDefaultsChangeNoServer(t *testing.T) {
	p := newPanel(t)
	before := p.serverOf("world").Spec.DeepCopy()
	if code, got := p.call("admin", "PUT", "/orgs/alpha/server-defaults", `{"loader":"paper","memory":"8Gi","properties":{"motd":"Defaults"},"join":"anyone","sleep":true}`); code != http.StatusOK {
		t.Fatalf("saved: %d %v", code, got)
	}
	if after := p.serverOf("world").Spec; !reflect.DeepEqual(*before, after) {
		t.Errorf("an existing server changed:\n%+v\n%+v", *before, after)
	}
	code, got := p.call("admin", "POST", "/orgs/alpha/servers", `{"name":"plain","spec":{"eula":true,"version":"1.21.4","state":"Stopped"}}`)
	if code != http.StatusCreated {
		t.Fatalf("made: %d %v", code, got)
	}
	made := p.serverOf("plain").Spec
	if made.Loader != "vanilla" || made.Resources.Memory.String() != "4Gi" || made.Properties["motd"] != "" || made.Sleep.Enabled {
		t.Errorf("a server made by the API took the defaults: %+v", made)
	}
}
