package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// renameAccount has Mojang say an account goes by another name now, and
// give its old one to another account, as Mojang does once it is let go.
func (m *mojangAccounts) renameAccount(from, to, nextOwner string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	uuid := m.known[strings.ToLower(from)]
	delete(m.known, strings.ToLower(from))
	delete(m.names, strings.ToLower(from))
	m.known[strings.ToLower(to)], m.names[strings.ToLower(to)] = uuid, to
	if nextOwner != "" {
		m.known[strings.ToLower(from)], m.names[strings.ToLower(from)] = nextOwner, from
	}
}

func (m *mojangAccounts) uuidLookups() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.askedUUIDs
	m.askedUUIDs = nil
	return out
}

// spec is world's settings, and its notes of whom the panel put on its
// lists.
func worldLists(t *testing.T, p *panel) (ops, whitelist string, uuids map[string]string, notes string) {
	t.Helper()
	mc := world(t, p)
	return strings.Join(mc.Spec.Ops, " "), strings.Join(mc.Spec.Whitelist, " "), mc.Spec.PlayerUUIDs,
		mc.Annotations[avsysv1.AnnotationAutoWhitelist] + " | " + mc.Annotations[avsysv1.AnnotationAutoOps]
}

// fileUUIDs is who a list's file has, as name=UUID.
func fileUUIDs(t *testing.T, g *listGame, file string) string {
	t.Helper()
	players, err := listFile(g.sc, dataRoot+"/"+file)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, pl := range players {
		out = append(out, pl.Name+"="+bareUUID(pl.UUID))
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

// A player named in a server's settings is kept with their account, and
// stays that player through a change of name: the name in the settings is
// brought up to date, and applied again after the rename, as on a fresh
// volume, the account is what goes on the lists, though the old name now
// belongs to someone else.
func TestRenamedPlayerInSettingsIsFollowed(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()
	m := newMojangAccounts("Steve")
	p.srv.catalog.http.Transport = m
	stefan := m.known["steve"]
	next := strings.Repeat("e", 32)
	// Added in Settings: the account is looked up as the name is added.
	if code, body := call(p, "admin", "PATCH", "/orgs/alpha/servers/world", `{"spec":{"whitelist":["Steve"],"ops":["Steve"],"autoOp":"off"}}`); code != http.StatusOK {
		t.Fatalf("adding Steve: %d %s", code, body)
	}
	if _, _, uuids, _ := worldLists(t, p); uuids["steve"] != dashedUUID(stefan) {
		t.Fatalf("Steve's account: %v", uuids)
	}

	g := runningWithLists(t, p)
	g.uuids = map[string]string{"steve": dashedUUID(stefan)}
	look := func() string {
		t.Helper()
		if err := p.srv.syncOps(ctx, world(t, p), nil); err != nil {
			t.Fatal(err)
		}
		return g.commands()
	}
	// The whitelist by its file and UUID; an operator by name, once Mojang
	// says the name is the account's.
	if got := look(); got != "op Steve; whitelist reload" {
		t.Errorf("put on: %s", got)
	}
	if got := fileUUIDs(t, g, "whitelist.json"); got != "Steve="+stefan {
		t.Errorf("whitelist.json: %s", got)
	}
	if got := look(); got != "" {
		t.Errorf("in step: %s", got)
	}

	// Steve becomes Stefan, and someone else takes the name Steve.
	m.renameAccount("Steve", "Stefan", next)
	p.srv.catalog.entries = map[string]cacheEntry{}
	g.uuids = map[string]string{"stefan": dashedUUID(stefan), "steve": dashedUUID(next)}

	// The names are brought up to date, and the notes with them. Nothing
	// is run: the game has the account already, by the name it had.
	budget := 10
	p.srv.refreshKeptNames(ctx, []avsysv1.MinecraftServer{*world(t, p)}, &budget)
	ops, whitelist, uuids, notes := worldLists(t, p)
	if ops != "Stefan" || whitelist != "Stefan" || uuids["stefan"] != dashedUUID(stefan) || len(uuids) != 1 || notes != "Stefan | Stefan" {
		t.Errorf("after the rename: ops %q whitelist %q uuids %v notes %q", ops, whitelist, uuids, notes)
	}
	if got := look(); got != "" {
		t.Errorf("renamed, on already: %s", got)
	}
	if got := gameLists(t, p); got["whitelist"] != "" || got["ops"] != "" {
		t.Errorf("shown as added in game: %v", got)
	}
	// Not looked up again for hours.
	m.uuidLookups()
	p.srv.refreshKeptNames(ctx, []avsysv1.MinecraftServer{*world(t, p)}, &budget)
	if got := m.uuidLookups(); len(got) != 0 {
		t.Errorf("looked up again at once: %v", got)
	}
	// The console offers them by the name they have now.
	code, body := call(p, "operator", "GET", "/orgs/alpha/known-players?server=world", "")
	if code != http.StatusOK {
		t.Fatalf("known players: %d %s", code, body)
	}
	var known []knownPlayer
	if err := json.Unmarshal([]byte(body), &known); err != nil {
		t.Fatal(err)
	}
	for _, k := range known {
		if bareUUID(k.UUID) == stefan && (k.Name != "Stefan" || !slices.Contains(k.Lists, "whitelist") || !slices.Contains(k.Lists, "ops")) {
			t.Errorf("Stefan offered as %+v", k)
		}
		if strings.EqualFold(k.Name, "Steve") {
			t.Errorf("the old name is offered: %+v", k)
		}
	}

	// Applied again on a fresh volume: Stefan's account goes on, not the
	// new Steve's.
	g.whitelist = nil
	g.saveWhitelist()
	g.setOps(nil)
	if got := look(); got != "op Stefan; whitelist reload" {
		t.Errorf("applied again: %s", got)
	}
	if got := fileUUIDs(t, g, "whitelist.json"); got != "Stefan="+stefan {
		t.Errorf("whitelist.json: %s", got)
	}
	if got := fileUUIDs(t, g, "ops.json"); got != "Stefan="+stefan {
		t.Errorf("ops.json: %s", got)
	}

	// Taken out of the settings: off by UUID, and the account goes once
	// nothing is left to take off.
	changeWorld(t, p, func(mc *avsysv1.MinecraftServer) { mc.Spec.Whitelist = nil })
	if got := look(); got != "whitelist reload" {
		t.Errorf("taken off the whitelist: %s", got)
	}
	if got := fileUUIDs(t, g, "whitelist.json"); got != "" {
		t.Errorf("whitelist.json: %s", got)
	}
	changeWorld(t, p, func(mc *avsysv1.MinecraftServer) { mc.Spec.Ops = nil })
	if got := look(); got != "deop Stefan" {
		t.Errorf("taken off the operators: %s", got)
	}
	if _, _, uuids, notes := worldLists(t, p); len(uuids) != 0 || notes != " | " {
		t.Errorf("accounts left: %v, notes %q", uuids, notes)
	}
}

// Applied again before the panel has heard of a rename: the old name is
// someone else's now. The whitelist goes by UUID all the same, and the
// operator is made by the name the account has now, found then.
func TestOldNameOfAnOperatorIsNotUsed(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()
	m := newMojangAccounts("Steve")
	p.srv.catalog.http.Transport = m
	stefan := m.known["steve"]
	next := strings.Repeat("e", 32)
	g := runningWithLists(t, p)
	m.renameAccount("Steve", "Stefan", next)
	g.uuids = map[string]string{"stefan": dashedUUID(stefan), "steve": dashedUUID(next)}
	changeWorld(t, p, func(mc *avsysv1.MinecraftServer) {
		mc.Spec.AutoOp = "off"
		mc.Spec.Whitelist, mc.Spec.Ops = []string{"Steve"}, []string{"Steve"}
		mc.Spec.PlayerUUIDs = map[string]string{"steve": dashedUUID(stefan)}
	})
	// Alex is added in Settings while the look is under way: the rename is
	// made over that, which stays.
	seen := world(t, p)
	changeWorld(t, p, func(mc *avsysv1.MinecraftServer) { mc.Spec.Whitelist = append(mc.Spec.Whitelist, "Alex") })
	if err := p.srv.syncOps(ctx, seen, nil); err != nil {
		t.Fatal(err)
	}
	if got := g.commands(); got != "op Stefan; whitelist reload" {
		t.Errorf("applied: %s", got)
	}
	if _, whitelist, _, _ := worldLists(t, p); whitelist != "Stefan Alex" {
		t.Errorf("whitelist after a change meanwhile: %q", whitelist)
	}
	changeWorld(t, p, func(mc *avsysv1.MinecraftServer) { mc.Spec.Whitelist = []string{"Stefan"} })
	g.commands()
	for _, file := range []string{"ops.json", "whitelist.json"} {
		if got := fileUUIDs(t, g, file); got != "Stefan="+stefan {
			t.Errorf("%s: %s", file, got)
		}
	}
	if ops, whitelist, uuids, _ := worldLists(t, p); ops != "Stefan" || whitelist != "Stefan" || uuids["stefan"] != dashedUUID(stefan) {
		t.Errorf("settings: ops %q whitelist %q %v", ops, whitelist, uuids)
	}
	// Mojang not answering: no operator is made by a name not known to be
	// theirs, for now.
	m.renameAccount("Stefan", "Stef", "")
	m.down = true
	p.srv.catalog.entries = map[string]cacheEntry{}
	g.setOps(nil)
	if err := p.srv.syncOps(ctx, world(t, p), nil); err != nil {
		t.Fatal(err)
	}
	if got := g.commands(); got != "" {
		t.Errorf("with Mojang down: %s", got)
	}
}

// A name found for an account is given to every server that names it, from
// one lookup.
func TestRenameReachesEveryServer(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()
	m := newMojangAccounts("Steve")
	p.srv.catalog.http.Transport = m
	uuid := dashedUUID(m.known["steve"])
	p.addServer("alpha", "other", "other.alpha.example")
	for _, name := range []string{"world", "other"} {
		mc := &avsysv1.MinecraftServer{}
		if err := p.srv.Client.Get(ctx, client.ObjectKey{Namespace: "mc-alpha", Name: name}, mc); err != nil {
			t.Fatal(err)
		}
		mc.Spec.Whitelist = []string{"Steve"}
		mc.Spec.PlayerUUIDs = map[string]string{"steve": uuid}
		if err := p.srv.Client.Update(ctx, mc); err != nil {
			t.Fatal(err)
		}
	}
	m.renameAccount("Steve", "Stefan", "")
	all := func() []avsysv1.MinecraftServer {
		var list avsysv1.MinecraftServerList
		if err := p.srv.Client.List(ctx, &list, client.InNamespace("mc-alpha")); err != nil {
			t.Fatal(err)
		}
		return list.Items
	}
	for range 2 {
		budget := 10
		p.srv.refreshKeptNames(ctx, all(), &budget)
	}
	for _, mc := range all() {
		if len(mc.Spec.PlayerUUIDs) > 0 && strings.Join(mc.Spec.Whitelist, " ") != "Stefan" {
			t.Errorf("%s: %v", mc.Name, mc.Spec.Whitelist)
		}
	}
	if got := m.uuidLookups(); len(got) != 1 {
		t.Errorf("looked up %d times", len(got))
	}
	// Even with no lookups left to make.
	m.renameAccount("Stefan", "Stef", "")
	p.srv.keptNameChecks.Store(bareUUID(uuid), nameCheck{at: time.Now(), name: "Stef"})
	budget := 0
	p.srv.refreshKeptNames(ctx, all(), &budget)
	for _, mc := range all() {
		if len(mc.Spec.PlayerUUIDs) > 0 && strings.Join(mc.Spec.Whitelist, " ") != "Stef" {
			t.Errorf("%s with none left: %v", mc.Name, mc.Spec.Whitelist)
		}
	}
}

// As many accounts are kept as two full lists, and as many again for
// those still to be taken off in game; past that, those go.
func TestPlayerUUIDsLimit(t *testing.T) {
	spec := &avsysv1.MinecraftServerSpec{PlayerUUIDs: map[string]string{}}
	for i := range maxPlayerUUIDs + 1 {
		spec.PlayerUUIDs[fmt.Sprintf("p%d", i)] = dashedUUID(fmt.Sprintf("%032x", i+1))
	}
	if err := checkPlayerUUIDs(spec.DeepCopy()); err == nil {
		t.Error("too many accounts taken")
	}
	spec.Whitelist = []string{"p1", "p2"}
	var noted []string
	for name := range spec.PlayerUUIDs {
		noted = append(noted, name)
	}
	tidyPlayerUUIDs(spec, noted)
	if len(spec.PlayerUUIDs) != 2 {
		t.Errorf("%d kept, want the two on the list", len(spec.PlayerUUIDs))
	}
}

// Names written before accounts were kept, as old servers and kubectl have
// them, keep working, and get their accounts: from the game's files, those
// the panel knows, and Mojang for a name just added. Bedrock players and
// servers with online-mode off go by name as before.
func TestPlainNamesGetAccounts(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()
	m := newMojangAccounts("Steve", "Alex", "Notch")
	p.srv.catalog.http.Transport = m
	g := runningWithLists(t, p)
	steve, alex := dashedUUID(m.known["steve"]), dashedUUID(m.known["alex"])
	g.uuids = map[string]string{"steve": steve, "alex": alex}
	// On the game's lists already, put there by name.
	g.whitelist = []string{"Steve", ".BedrockGuy"}
	g.joined = []string{".BedrockGuy"}
	g.uuids[".bedrockguy"] = "00000000-0000-0000-0009-01f64f65c7c3"
	g.saveWhitelist()
	g.setOps([]string{"Alex"})
	changeWorld(t, p, func(mc *avsysv1.MinecraftServer) {
		mc.Spec.AutoOp = "off"
		mc.Spec.Whitelist = []string{"Steve", ".BedrockGuy"}
		mc.Spec.Ops = []string{"Alex"}
	})
	if err := p.srv.syncOps(ctx, world(t, p), nil); err != nil {
		t.Fatal(err)
	}
	if got := g.commands(); got != "" {
		t.Errorf("on already: %s", got)
	}
	_, _, uuids, _ := worldLists(t, p)
	if uuids["steve"] != steve || uuids["alex"] != alex || len(uuids) != 2 {
		t.Errorf("accounts from the game's files: %v", uuids)
	}
	if got := m.lookups(); len(got) != 0 {
		t.Errorf("asked Mojang: %v", got)
	}

	// Added in Settings, the server stopped: Ada is a member, whose account
	// the panel knows; Notch is looked up. Neither Steve nor the Bedrock
	// player is.
	p.setPhase("alpha", "world", avsysv1.PhaseStopped)
	if code, body := call(p, "admin", "PATCH", "/orgs/alpha/servers/world", `{"spec":{"whitelist":["Steve",".BedrockGuy","Ada","Notch"]}}`); code != http.StatusOK {
		t.Fatalf("adding: %d %s", code, body)
	}
	_, _, uuids, _ = worldLists(t, p)
	if uuids["ada"] != dashedUUID(strings.Repeat("3", 32)) || uuids["notch"] != dashedUUID(m.known["notch"]) || uuids["steve"] != steve {
		t.Errorf("accounts of those added: %v", uuids)
	}
	if got := m.lookups(); strings.Join(got, ",") != "notch" {
		t.Errorf("asked Mojang about %v", got)
	}
	// Another change asks Mojang nothing of names it has.
	if code, body := call(p, "admin", "PATCH", "/orgs/alpha/servers/world", `{"spec":{"properties":{"motd":"hi"}}}`); code != http.StatusOK {
		t.Fatalf("another change: %d %s", code, body)
	}
	if got := m.lookups(); len(got) != 0 {
		t.Errorf("asked Mojang about %v", got)
	}

	// A request may give an account, and is held to what one is.
	for body, want := range map[string]int{
		`{"spec":{"playerUUIDs":{"steve":"not-a-uuid"}}}`:                                                              http.StatusBadRequest,
		`{"spec":{"playerUUIDs":{"bad name":"` + steve + `"}}}`:                                                        http.StatusBadRequest,
		`{"spec":{"whitelist":["Herobrine"],"playerUUIDs":{"Herobrine":"` + strings.ToUpper(m.known["notch"]) + `"}}}`: http.StatusOK,
	} {
		if code, b := call(p, "admin", "PATCH", "/orgs/alpha/servers/world", body); code != want {
			t.Errorf("%s: %d %s, want %d", body, code, b, want)
		}
	}
	// Ada and Notch go with their names. Steve and Alex stay for now: the
	// panel put them on the game's lists, and takes them off by UUID.
	if _, _, uuids, _ := worldLists(t, p); len(uuids) != 3 || uuids["herobrine"] != dashedUUID(m.known["notch"]) || uuids["steve"] != steve || uuids["alex"] != alex {
		t.Errorf("an account given: %v", uuids)
	}

	// online-mode off: names, as the game makes UUIDs of its own.
	if code, b := call(p, "admin", "PATCH", "/orgs/alpha/servers/world", `{"spec":{"whitelist":["Alex"],"properties":{"online-mode":"false"}}}`); code != http.StatusOK {
		t.Fatalf("offline: %d %s", code, b)
	}
	if mc := world(t, p); mc.Spec.PlayerUUID("alex") != "" || len(mc.Spec.PlayerUUIDs) > 3 {
		t.Errorf("accounts with online-mode off: %v", mc.Spec.PlayerUUIDs)
	}
	if got := m.lookups(); len(got) != 0 {
		t.Errorf("asked Mojang with online-mode off: %v", got)
	}
}

// A server whose own server.properties turns online-mode off, which its
// settings do not say, has no accounts noted: the game makes its own.
func TestOfflineFilesDropAccounts(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()
	g := runningWithLists(t, p)
	f, err := g.sc.Create(dataRoot + "/server.properties")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write([]byte("online-mode=false\n"))
	f.Close()
	changeWorld(t, p, func(mc *avsysv1.MinecraftServer) {
		mc.Spec.AutoOp = "off"
		mc.Spec.Whitelist = []string{"Steve"}
		mc.Spec.PlayerUUIDs = map[string]string{"steve": dashedUUID(strings.Repeat("a", 32))}
	})
	if err := p.srv.syncOps(ctx, world(t, p), nil); err != nil {
		t.Fatal(err)
	}
	if got := g.commands(); got != "whitelist add Steve" {
		t.Errorf("offline: %s", got)
	}
	if _, _, uuids, _ := worldLists(t, p); len(uuids) != 0 {
		t.Errorf("accounts kept: %v", uuids)
	}
}

// Copies, servers made from templates and snapshots, and restores keep the
// accounts with the names; a name a copy is given takes its own, not one
// left from the original.
func TestPlayerUUIDsGoWithTheSettings(t *testing.T) {
	steve, alex := dashedUUID(strings.Repeat("a", 32)), dashedUUID(strings.Repeat("b", 32))
	recorded := &avsysv1.MinecraftServerSpec{Whitelist: []string{"Steve"}, Ops: []string{"Alex"}, PlayerUUIDs: map[string]string{"steve": steve, "alex": alex}}
	got := fromSnapshot(&avsysv1.MinecraftServerSpec{}, recorded, nil)
	if !slices.Equal(got.Whitelist, recorded.Whitelist) || got.PlayerUUIDs["steve"] != steve || got.PlayerUUIDs["alex"] != alex {
		t.Errorf("copied: %+v", got)
	}
	given := &avsysv1.MinecraftServerSpec{Whitelist: []string{"Steve", "Notch"}, PlayerUUIDs: map[string]string{"notch": dashedUUID(strings.Repeat("c", 32))}}
	got = fromSnapshot(given, recorded, map[string]json.RawMessage{"whitelist": nil})
	if got.PlayerUUIDs["notch"] == "" || got.PlayerUUIDs["steve"] != steve {
		t.Errorf("copied with a whitelist given: %v", got.PlayerUUIDs)
	}
	restored := &avsysv1.MinecraftServerSpec{Whitelist: []string{"Other"}}
	restoreSoftware(restored, recorded)
	if !slices.Equal(restored.Whitelist, recorded.Whitelist) || restored.PlayerUUIDs["steve"] != steve {
		t.Errorf("restored: %+v", restored)
	}

	// A name added where an account was left for it from before: that one
	// is not taken, as the name may be someone else's now.
	p := newPanel(t)
	m := newMojangAccounts("Steve")
	p.srv.catalog.http.Transport = m
	a := &access{Org: orgNamed(t, p, "alpha")}
	previous := &avsysv1.MinecraftServerSpec{PlayerUUIDs: map[string]string{"steve": alex}}
	spec := &avsysv1.MinecraftServerSpec{Whitelist: []string{"Steve"}, PlayerUUIDs: map[string]string{"steve": alex}}
	p.srv.fillPlayerUUIDs(context.Background(), a, spec, previous, nil, true)
	if spec.PlayerUUIDs["steve"] != dashedUUID(m.known["steve"]) {
		t.Errorf("left from before: %v", spec.PlayerUUIDs)
	}
}

// A stopped server's lists, read from its files, show a renamed player by
// the name they have now, and not as added in game.
func TestRenamedPlayerOfAStoppedServer(t *testing.T) {
	p := newPanel(t)
	sc := filesFrom(t, p, sftp.InMemHandler())
	uuid := dashedUUID(strings.Repeat("a", 32))
	if err := writeListFile(sc, dataRoot+"/whitelist.json", []map[string]any{{"uuid": uuid, "name": "Steve"}}); err != nil {
		t.Fatal(err)
	}
	changeWorld(t, p, func(mc *avsysv1.MinecraftServer) {
		mc.Spec.Whitelist = []string{"Stefan"}
		mc.Spec.PlayerUUIDs = map[string]string{"stefan": uuid}
	})
	if got := gameLists(t, p); got["whitelist"] != "" {
		t.Errorf("added in game: %v", got)
	}
}

func orgNamed(t *testing.T, p *panel, slug string) *store.Org {
	t.Helper()
	org, err := p.srv.Store.OrgBySlug(context.Background(), slug)
	if err != nil {
		t.Fatal(err)
	}
	return org
}

// A server's list saved as a list of players takes those its settings name
// by the accounts noted, not by looking their names up again.
func TestSavedFromAServerByAccount(t *testing.T) {
	p := newPanel(t)
	m := newMojangAccounts("Stefan")
	p.srv.catalog.http.Transport = m
	stefan := dashedUUID(strings.Repeat("9", 32))
	changeWorld(t, p, func(mc *avsysv1.MinecraftServer) {
		mc.Spec.Whitelist = []string{"Stefan"}
		mc.Spec.PlayerUUIDs = map[string]string{"stefan": stefan}
	})
	code, body := call(p, "admin", "POST", "/orgs/alpha/player-lists", `{"name":"Friends","fromServer":"world","list":"whitelist"}`)
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("saving: %d %s", code, body)
	}
	var got listAnswer
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Players) != 1 || got.Players[0].UUID != bareUUID(stefan) || got.Players[0].Name != "Stefan" {
		t.Errorf("saved: %+v", got.Players)
	}
	if asked := m.lookups(); len(asked) != 0 {
		t.Errorf("asked Mojang about %v", asked)
	}
}
