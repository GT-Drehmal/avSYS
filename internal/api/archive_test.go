package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/controller"
)

// An admin archives a server: it is stopped, asleep or not, and marked.
// Nothing then starts it, wakes it, snapshots, restores, copies or moves it,
// or opens its files, until it is unarchived. Freeing its space needs
// snapshots, and bringing it back from them is told which one comes back.
func TestArchivingAServer(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()
	key := client.ObjectKey{Namespace: "mc-alpha", Name: "world"}
	mc := p.serverOf("world")
	orig := mc.DeepCopy()
	mc.Spec.State = avsysv1.StateRunning
	mc.Annotations = map[string]string{avsysv1.AnnotationAsleep: "x"}
	if err := p.srv.Client.Patch(ctx, mc, client.MergeFrom(orig)); err != nil {
		t.Fatal(err)
	}

	for _, who := range []string{"operator", "viewer"} {
		if code, _ := p.do(who, "POST", "/orgs/alpha/servers/world/archive?wait=true", ""); code != http.StatusForbidden {
			t.Errorf("%s archiving: %d, want 403", who, code)
		}
	}
	if code, why := p.do("owner", "POST", "/orgs/alpha/servers/world/archive?wait=true", `{"free":true}`); code != http.StatusServiceUnavailable || why != "backups_unavailable" {
		t.Errorf("freeing its space without snapshots: %d %q", code, why)
	}
	code, got := p.call("admin", "POST", "/orgs/alpha/servers/world/archive?wait=true", "")
	if code != http.StatusOK || got["archived"] != "kept" {
		t.Fatalf("archiving: %d %v", code, got)
	}
	mc = p.serverOf("world")
	if mc.Spec.State != avsysv1.StateStopped || mc.Annotations[avsysv1.AnnotationAsleep] != "" || !controller.Archived(mc) {
		t.Errorf("archived as %s, asleep %q, marked %q", mc.Spec.State, mc.Annotations[avsysv1.AnnotationAsleep], mc.Annotations[avsysv1.AnnotationArchived])
	}
	if p.srv.ops.current(key.Namespace, key.Name) != nil {
		t.Error("the claim was kept")
	}
	if code, why := p.do("owner", "POST", "/orgs/alpha/servers/world/archive", ""); code != http.StatusConflict || why != "archived" {
		t.Errorf("archiving again: %d %q", code, why)
	}

	p.srv.Backups.Restic = "true"
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/orgs/alpha/servers/world/start", ""},
		{"POST", "/orgs/alpha/servers/world/restart", ""},
		{"PATCH", "/orgs/alpha/servers/world", `{"spec":{"state":"Running"}}`},
		{"POST", "/orgs/alpha/servers/world/snapshots", ""},
		{"POST", "/orgs/alpha/servers", `{"name":"copy","fromServer":"world"}`},
	} {
		if code, why := p.do("owner", c.method, c.path, c.body); code != http.StatusConflict || why != "archived" {
			t.Errorf("%s %s: %d %q, want 409 archived", c.method, c.path, code, why)
		}
	}
	if _, err := p.srv.AuthorizeWorkspace(ctx, p.users["operator"], "alpha", "world"); err == nil {
		t.Error("a shell was let into an archived server")
	}
	// Its settings can still be changed, and it can be stopped, which it is.
	if code, why := p.do("admin", "PATCH", "/orgs/alpha/servers/world", `{"spec":{"displayName":"Old world"}}`); code != http.StatusOK {
		t.Errorf("changing an archived server's settings: %d %q", code, why)
	}
	if p.serverOf("world").Spec.State != avsysv1.StateStopped || !controller.Archived(p.serverOf("world")) {
		t.Error("a change of its settings started or unarchived it")
	}
	// Not in the scheduled snapshots, which would only fail.
	p.addServer("alpha", "second", "")
	var owed []string
	for _, g := range p.srv.owedServers(ctx, time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)) {
		for _, s := range g.servers {
			owed = append(owed, s.Name)
		}
	}
	if fmt.Sprint(owed) != "[second]" {
		t.Errorf("owed a scheduled snapshot: %v, want only second", owed)
	}

	if code, _ := p.do("operator", "POST", "/orgs/alpha/servers/world/unarchive", ""); code != http.StatusForbidden {
		t.Errorf("an operator unarchiving: %d", code)
	}
	code, got = p.call("admin", "POST", "/orgs/alpha/servers/world/unarchive", "")
	if code != http.StatusOK || got["archived"] != nil {
		t.Fatalf("unarchiving: %d %v", code, got)
	}
	if mc := p.serverOf("world"); controller.Archived(mc) || mc.Spec.State != avsysv1.StateStopped {
		t.Errorf("unarchived as %s, marked %q", mc.Spec.State, mc.Annotations[avsysv1.AnnotationArchived])
	}
	if code, why := p.do("admin", "POST", "/orgs/alpha/servers/world/unarchive", ""); code != http.StatusConflict || why != "not_archived" {
		t.Errorf("unarchiving one that is not: %d %q", code, why)
	}

	// Deleted, it takes no final snapshot, so one with no snapshot to be
	// brought back from is not deleted on that word.
	if err := p.srv.markArchived(ctx, key, controller.ArchivedKept); err != nil {
		t.Fatal(err)
	}
	if code, why := p.do("owner", "DELETE", "/orgs/alpha/servers/world", ""); code == http.StatusNoContent {
		t.Errorf("an archived server with no snapshot was deleted as if it could be brought back (%q)", why)
	}
	if !controller.Archived(p.serverOf("world")) {
		t.Fatal("the server is gone")
	}
	if err := p.srv.markArchived(ctx, key, ""); err != nil {
		t.Fatal(err)
	}

	// One whose space was freed comes back from its newest snapshot only.
	if err := p.srv.markArchived(ctx, key, controller.ArchivedFreed); err != nil {
		t.Fatal(err)
	}
	p.srv.Backups.Restic = ""
	if code, why := p.do("admin", "POST", "/orgs/alpha/servers/world/unarchive", `{"snapshot":"abcdef12"}`); code != http.StatusServiceUnavailable || why != "backups_unavailable" {
		t.Errorf("unarchiving from snapshots that are not there: %d %q", code, why)
	}
	if !controller.SpaceFreed(p.serverOf("world")) {
		t.Error("a server that could not be unarchived was")
	}
}

// A library world or template is archived, and taken out again, by whoever
// may change it.
func TestArchivingWorldsAndTemplates(t *testing.T) {
	l := newLibraryPanel(t, nil)
	p := l.p
	tpl := l.made("admin", "POST", "/orgs/alpha/templates", `{"name":"Survival","snapshot":"`+l.src+`"}`, http.StatusCreated)
	world := l.made("operator", "POST", "/orgs/alpha/worlds?wait=true", `{"name":"Survival","snapshot":"`+l.src+`"}`, http.StatusCreated)
	worldPath, tplPath := "/orgs/alpha/worlds/"+world["id"].(string), "/orgs/alpha/templates/"+tpl["id"].(string)

	if code, _ := p.call("viewer", "PATCH", worldPath, `{"archived":true}`); code != http.StatusForbidden {
		t.Errorf("a viewer archiving a world: %d", code)
	}
	if code, got := p.call("operator", "PATCH", worldPath, `{"archived":true}`); code != 200 || got["archivedAt"] == nil {
		t.Errorf("archiving a world: %d %v", code, got)
	}
	if code, got := p.call("admin", "PATCH", tplPath, `{"archived":true}`); code != 200 || got["archivedAt"] == nil {
		t.Errorf("archiving a template: %d %v", code, got)
	}
	// Still listed, saying so: the lists and pickers leave them out.
	_, worlds := p.list("viewer", "/orgs/alpha/worlds")
	_, templates := p.list("viewer", "/orgs/alpha/templates")
	if len(worlds) != 1 || worlds[0]["archivedAt"] == nil || len(templates) != 1 || templates[0]["archivedAt"] == nil {
		t.Errorf("listed: %v %v", worlds, templates)
	}
	if code, got := p.call("operator", "PATCH", worldPath, `{"archived":false}`); code != 200 || got["archivedAt"] != nil {
		t.Errorf("unarchiving a world: %d %v", code, got)
	}
}
