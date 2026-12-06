package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/sshgw"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// list sends a request whose answer is a list, as the named person.
func (p *panel) list(who, path string) (int, []map[string]any) {
	p.t.Helper()
	req := httptest.NewRequest("GET", "/api/v1"+path, nil)
	req.Header.Set("Authorization", "Bearer "+p.tokens[who])
	rec := httptest.NewRecorder()
	p.h.ServeHTTP(rec, req)
	var out []map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// An organization's admins make its groups; everyone in it sees them. A
// server is put in one by admins, alone or as it is made, and the group is
// the panel's: never in the server's resource.
func TestGroups(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()

	for _, who := range []string{"operator", "viewer", "outsider"} {
		if code, _ := p.call(who, "POST", "/orgs/alpha/groups", `{"name":"Events"}`); code != http.StatusForbidden && code != http.StatusNotFound {
			t.Errorf("%s made a group: %d", who, code)
		}
	}
	code, events := p.call("admin", "POST", "/orgs/alpha/groups", `{"name":"  Events ","color":"gold"}`)
	if code != http.StatusCreated || events["name"] != "Events" || events["color"] != "gold" {
		t.Fatalf("made: %d %v", code, events)
	}
	eventsID := events["id"].(string)
	for _, bad := range []string{`{"name":""}`, `{"name":"` + strings.Repeat("a", 41) + `"}`, `{"name":"a\nb"}`, `{"name":"Dev","color":"chartreuse"}`} {
		if code, got := p.call("admin", "POST", "/orgs/alpha/groups", bad); code != http.StatusBadRequest {
			t.Errorf("%.40s: %d %v, want 400", bad, code, got)
		}
	}
	if code, _ := p.call("admin", "POST", "/orgs/alpha/groups", `{"name":"EVENTS"}`); code != http.StatusConflict {
		t.Errorf("the same name again: %d, want 409", code)
	}
	_, tests := p.call("admin", "POST", "/orgs/alpha/groups", `{"name":"Tests"}`)
	testsID := tests["id"].(string)
	if code, list := p.list("viewer", "/orgs/alpha/groups"); code != 200 || len(list) != 2 || list[0]["name"] != "Events" || list[1]["name"] != "Tests" {
		t.Errorf("listed: %d %v", code, list)
	}
	if code, got := p.call("admin", "PATCH", "/orgs/alpha/groups/"+testsID, `{"color":"teal"}`); code != 200 || got["name"] != "Tests" || got["color"] != "teal" {
		t.Errorf("coloured: %d %v", code, got)
	}
	if code, _ := p.call("operator", "PATCH", "/orgs/alpha/groups/"+testsID, `{"name":"Mine"}`); code != http.StatusForbidden {
		t.Errorf("an operator renamed a group: %d", code)
	}

	// Made in a group.
	code, made := p.call("owner", "POST", "/orgs/alpha/servers", `{"name":"halloween","group":"`+eventsID+`","spec":{"eula":true,"version":"1.21.4"}}`)
	if code != http.StatusCreated || made["group"] != eventsID {
		t.Fatalf("made in a group: %d %v", code, made["group"])
	}
	if code, _ := p.call("owner", "POST", "/orgs/alpha/servers", `{"name":"nowhere","group":"nope","spec":{"eula":true,"version":"1.21.4"}}`); code != http.StatusBadRequest {
		t.Errorf("made in a group that is not there: %d", code)
	}
	if code, _ := p.call("admin", "GET", "/orgs/alpha/servers/nowhere", ""); code != http.StatusNotFound {
		t.Error("a server was made in a group that is not there")
	}
	mc := &avsysv1.MinecraftServer{}
	if err := p.srv.Client.Get(ctx, client.ObjectKey{Namespace: "mc-alpha", Name: "halloween"}, mc); err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(mc); strings.Contains(string(raw), eventsID) {
		t.Errorf("the group is in the server's resource: %s", raw)
	}

	// Moved alone, even while the server is busy, and with its settings.
	if _, ok := p.srv.ops.begin("mc-alpha", "alpha", "halloween", kindSnapshot, ""); !ok {
		t.Fatal("could not claim the server")
	}
	if code, got := p.call("admin", "PATCH", "/orgs/alpha/servers/halloween", `{"group":"`+testsID+`"}`); code != 200 || got["group"] != testsID {
		t.Errorf("moved alone: %d %v", code, got["group"])
	}
	p.srv.ops.end("mc-alpha", "halloween")
	if code, got := p.call("admin", "PATCH", "/orgs/alpha/servers/halloween", `{"group":"`+eventsID+`","spec":{"displayName":"Halloween"}}`); code != 200 || got["group"] != eventsID {
		t.Errorf("moved with its settings: %d %v", code, got["group"])
	}
	if code, _ := p.call("operator", "PATCH", "/orgs/alpha/servers/halloween", `{"group":""}`); code != http.StatusForbidden {
		t.Errorf("an operator moved a server: %d", code)
	}
	if code, _ := p.call("admin", "PATCH", "/orgs/alpha/servers/halloween", `{"group":"nope"}`); code != http.StatusBadRequest {
		t.Errorf("moved into a group that is not there: %d", code)
	}
	// Another organization's group is not one of this one's.
	if code, beta := p.call("root", "POST", "/orgs/beta/groups", `{"name":"Theirs"}`); code == http.StatusCreated {
		if code, _ := p.call("root", "PATCH", "/orgs/alpha/servers/halloween", `{"group":"`+beta["id"].(string)+`"}`); code != http.StatusBadRequest {
			t.Errorf("moved into another organization's group: %d", code)
		}
	}
	code, servers := p.list("viewer", "/orgs/alpha/servers")
	found := false
	for _, s := range servers {
		if s["name"] == "halloween" {
			found = s["group"] == eventsID
		} else if s["group"] != "" {
			t.Errorf("%v is in a group", s["name"])
		}
	}
	if code != 200 || !found {
		t.Errorf("listed: %d %v", code, servers)
	}

	// Deleting a group leaves what was in it in none.
	if code, _ := p.call("admin", "DELETE", "/orgs/alpha/groups/"+eventsID, ""); code != http.StatusNoContent {
		t.Fatalf("deleting: %d", code)
	}
	if code, got := p.call("viewer", "GET", "/orgs/alpha/servers/halloween", ""); code != 200 || got["group"] != "" {
		t.Errorf("after its group went: %d %v", code, got["group"])
	}
	if code, _ := p.call("admin", "DELETE", "/orgs/alpha/groups/"+eventsID, ""); code != http.StatusNotFound {
		t.Errorf("deleted twice: %d", code)
	}

	// Deleted with nothing to bring it back from, its group goes: a server
	// made under its name later is not in it.
	if code, _ := p.call("admin", "PATCH", "/orgs/alpha/servers/halloween", `{"group":"`+testsID+`"}`); code != 200 {
		t.Fatal(code)
	}
	if code, _ := p.call("owner", "DELETE", "/orgs/alpha/servers/halloween", ""); code != http.StatusNoContent {
		t.Fatal(code)
	}
	org, _ := p.srv.Store.OrgBySlug(ctx, "alpha")
	if id, _ := p.srv.Store.GroupOf(ctx, org.ID, store.GroupServer, "halloween"); id != "" {
		t.Errorf("a deleted server's group stayed: %q", id)
	}
	if code, got := p.call("owner", "POST", "/orgs/alpha/servers", `{"name":"halloween","spec":{"eula":true,"version":"1.21.4"}}`); code != http.StatusCreated || got["group"] != "" {
		t.Errorf("a new server under the name: %d %v", code, got["group"])
	}
}

// A copy is in its original's group unless it is given another.
func TestACopyIsInItsOriginalsGroup(t *testing.T) {
	p := newPanel(t)
	p.srv.Backups.Restic = "true"
	held := dialHeld{dialed: make(chan struct{}, 4)}
	p.srv.Gateway = &sshgw.Gateway{Dialer: held}
	_, events := p.call("admin", "POST", "/orgs/alpha/groups", `{"name":"Events"}`)
	_, tests := p.call("admin", "POST", "/orgs/alpha/groups", `{"name":"Tests"}`)
	if code, _ := p.call("admin", "PATCH", "/orgs/alpha/servers/world", `{"group":"`+events["id"].(string)+`"}`); code != 200 {
		t.Fatal(code)
	}
	for _, c := range []struct{ name, group, want string }{
		{"copy", "", events["id"].(string)},
		{"other", `,"group":"` + tests["id"].(string) + `"`, tests["id"].(string)},
		{"bare", `,"group":""`, ""},
	} {
		code, got := p.call("owner", "POST", "/orgs/alpha/servers", `{"name":"`+c.name+`","fromServer":"world"`+c.group+`}`)
		if code != http.StatusCreated || got["group"] != c.want {
			t.Errorf("%s: %d %v, want group %q", c.name, code, got["group"], c.want)
		}
		if code, _ := p.call("owner", "DELETE", "/orgs/alpha/servers/"+c.name, ""); code != http.StatusNoContent {
			t.Fatalf("deleting %s: %d", c.name, code)
		}
		deadline := time.Now().Add(10 * time.Second)
		for p.srv.ops.current("mc-alpha", "world") != nil {
			if time.Now().After(deadline) {
				t.Fatal("the original is still held")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// Worlds and templates are put in the same groups. One saved from a server,
// or a snapshot of one, is in its group; a server made from a template is
// in the template's.
func TestGroupsTravelWithWorldsAndTemplates(t *testing.T) {
	l := newLibraryPanel(t, nil)
	p := l.p
	ctx := context.Background()
	org, _ := p.srv.Store.OrgBySlug(ctx, "alpha")
	_, events := p.call("admin", "POST", "/orgs/alpha/groups", `{"name":"Events","color":"rose"}`)
	eventsID := events["id"].(string)
	// The snapshot's server, gone, was in it.
	if err := p.srv.Store.SetGroupOf(ctx, org.ID, store.GroupServer, "survival", eventsID); err != nil {
		t.Fatal(err)
	}
	tpl := l.made("admin", "POST", "/orgs/alpha/templates", `{"name":"Survival","snapshot":"`+l.src+`"}`, http.StatusCreated)
	if tpl["group"] != eventsID {
		t.Errorf("a template from a snapshot: %v", tpl["group"])
	}
	other := l.made("admin", "POST", "/orgs/alpha/templates", `{"name":"Other","snapshot":"`+l.src+`","group":""}`, http.StatusCreated)
	if other["group"] != "" {
		t.Errorf("a template given no group: %v", other["group"])
	}
	copied := l.made("admin", "POST", "/orgs/alpha/templates", `{"name":"Copied","template":"`+tpl["id"].(string)+`"}`, http.StatusCreated)
	if copied["group"] != eventsID {
		t.Errorf("a template's copy: %v", copied["group"])
	}
	world := l.made("operator", "POST", "/orgs/alpha/worlds?wait=true", `{"name":"Survival","snapshot":"`+l.src+`"}`, http.StatusCreated)
	if world["group"] != eventsID {
		t.Errorf("a world from a snapshot: %v", world["group"])
	}
	upload := l.made("operator", "POST", "/orgs/alpha/worlds/upload?name=Island&root=saves%2FIsland&version=1.21.4&file=island.zip&group="+eventsID, string(islandZip(t)), http.StatusCreated)
	if upload["group"] != eventsID {
		t.Errorf("an uploaded world: %v", upload["group"])
	}

	// Moved by whoever may change them.
	if code, got := p.call("operator", "PATCH", "/orgs/alpha/worlds/"+world["id"].(string), `{"group":""}`); code != 200 || got["group"] != "" {
		t.Errorf("a world moved: %d %v", code, got["group"])
	}
	if code, got := p.call("admin", "PATCH", "/orgs/alpha/templates/"+other["id"].(string), `{"group":"`+eventsID+`"}`); code != 200 || got["group"] != eventsID {
		t.Errorf("a template moved: %d %v", code, got["group"])
	}
	if code, _ := p.call("admin", "PATCH", "/orgs/alpha/templates/"+other["id"].(string), `{"group":"nope"}`); code != http.StatusBadRequest {
		t.Errorf("a template moved into a group that is not there: %d", code)
	}
	code, worlds := p.list("viewer", "/orgs/alpha/worlds")
	if code != 200 || len(worlds) != 2 {
		t.Fatalf("worlds: %d %v", code, worlds)
	}
	code, templates := p.list("viewer", "/orgs/alpha/templates")
	n := 0
	for _, t := range templates {
		if t["group"] == eventsID {
			n++
		}
	}
	if code != 200 || n != 3 {
		t.Errorf("templates in the group: %d %d %v", code, n, templates)
	}

	// Deleted, a template or world leaves the group; a group deleted
	// leaves them in none.
	if code, _ := p.call("admin", "DELETE", "/orgs/alpha/templates/"+copied["id"].(string), ""); code != http.StatusNoContent && code != 200 {
		t.Fatalf("deleting a template: %d", code)
	}
	if grouped, _ := p.srv.Store.Grouped(ctx, org.ID, store.GroupTemplate); len(grouped) != 2 {
		t.Errorf("templates grouped after one was deleted: %v", grouped)
	}
	if code, _ := p.call("admin", "DELETE", "/orgs/alpha/groups/"+eventsID, ""); code != http.StatusNoContent {
		t.Fatal(code)
	}
	if code, got := p.call("viewer", "GET", "/orgs/alpha/worlds/"+upload["id"].(string), ""); code != 200 || got["group"] != "" {
		t.Errorf("a world after its group went: %d %v", code, got["group"])
	}
}
