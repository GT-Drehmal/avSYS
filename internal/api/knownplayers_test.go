package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/pkg/sftp"
	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// knownNames asks for the players an organization knows, as "name" or
// "name(bedrock)", in the order given.
func knownNames(t *testing.T, p *panel, who, org string) (int, string) {
	t.Helper()
	code, body := call(p, who, "GET", "/orgs/"+org+"/known-players", "")
	if code != http.StatusOK {
		return code, body
	}
	var players []knownPlayer
	if err := json.Unmarshal([]byte(body), &players); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	var out []string
	for _, pl := range players {
		if pl.UUID == "" {
			t.Errorf("%s has no UUID", pl.Name)
		}
		if pl.Bedrock {
			out = append(out, pl.Name+"(bedrock)")
		} else {
			out = append(out, pl.Name)
		}
	}
	return code, strings.Join(out, " ")
}

// writeFile puts a file into a server's files.
func writeFile(t *testing.T, sc *sftp.Client, name, content string) {
	t.Helper()
	f, err := sc.Create(dataRoot + "/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

// The players an organization knows are its members' accounts, its saved
// lists' players, who is on its servers and who has joined them, each once,
// by name; never another organization's.
func TestKnownPlayers(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()
	alpha, err := p.srv.Store.OrgBySlug(ctx, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	beta, err := p.srv.Store.OrgBySlug(ctx, "beta")
	if err != nil {
		t.Fatal(err)
	}
	uuid := func(c byte) string { return strings.Repeat(string(c), 32) }
	const timUUID = "00000000-0000-0000-0009-01f2b3c4d5e6"

	// A member's two accounts.
	if err := p.srv.Store.AddMinecraftAccount(ctx, p.users["operator"].ID, &store.MinecraftAccount{UUID: uuid('a'), Name: "Ada"}, true); err != nil {
		t.Fatal(err)
	}
	if err := p.srv.Store.AddMinecraftAccount(ctx, p.users["operator"].ID, &store.MinecraftAccount{UUID: uuid('b'), Name: "Bob_alt"}, false); err != nil {
		t.Fatal(err)
	}
	// A saved list, with a Bedrock player, and Ada again.
	if err := p.srv.Store.CreatePlayerList(ctx, &store.PlayerList{OrgID: alpha.ID, Name: "Club", Players: []store.ListPlayer{
		{UUID: uuid('c'), Name: "carl"}, {UUID: uuid('a'), Name: "Ada"}, {UUID: bareUUID(timUUID), Name: "Tim203", Kind: store.KindBedrock},
	}}); err != nil {
		t.Fatal(err)
	}
	// Who is on world now, and who has joined it: Ada under an old name,
	// Tim through Floodgate, and what is not a player.
	world := &avsysv1.MinecraftServer{}
	world.Namespace, world.Name = p.srv.Namespace("alpha"), "world"
	if err := p.srv.Client.Get(ctx, client.ObjectKeyFromObject(world), world); err != nil {
		t.Fatal(err)
	}
	world.Status.Players = &avsysv1.PlayersStatus{Online: 1, Sample: []avsysv1.OnlinePlayer{{Name: "Dave", ID: "dddddddd-dddd-dddd-dddd-dddddddddddd"}, {Name: "Anonymous Player", ID: "00000000-0000-0000-0000-000000000000"}}}
	if err := p.srv.Client.Status().Update(ctx, world); err != nil {
		t.Fatal(err)
	}
	sc := filesFrom(t, p, sftp.InMemHandler())
	writeFile(t, sc, userCache, `[
		{"name":"AdaOld","uuid":"aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa","expiresOn":"2026-12-30 10:00:00 +0000"},
		{"name":"Eve","uuid":"eeeeeeee-eeee-eeee-eeee-eeeeeeeeeeee","expiresOn":"2026-12-29 10:00:00 +0000"},
		{"name":".Tim203","uuid":"`+timUUID+`","expiresOn":"2026-12-28 10:00:00 +0000"},
		{"name":"@a","uuid":"ffffffff-ffff-ffff-ffff-ffffffffffff"},
		{"name":"NoUUID","uuid":"x"}
	]`)

	// Another organization's players, on its list and its server.
	if err := p.srv.Store.CreatePlayerList(ctx, &store.PlayerList{OrgID: beta.ID, Name: "Secret", Players: []store.ListPlayer{{UUID: uuid('9'), Name: "BetaListed"}}}); err != nil {
		t.Fatal(err)
	}
	p.addServer("beta", "hidden", "play.beta.example")
	writeFile(t, orgFilesFrom(t, p, "beta", "hidden", sftp.InMemHandler()), userCache, `[{"name":"BetaJoined","uuid":"88888888-8888-8888-8888-888888888888"}]`)

	const want = "Ada Bob_alt carl Dave Eve Tim203(bedrock)"
	if code, got := knownNames(t, p, "viewer", "alpha"); code != http.StatusOK || got != want {
		t.Errorf("alpha's players: %d %s, want %s", code, got, want)
	}
	if code, got := knownNames(t, p, "outsider", "beta"); code != http.StatusOK || got != "BetaJoined BetaListed" {
		t.Errorf("beta's players: %d %s", code, got)
	}
	// Nobody outside an organization is told its players.
	for _, who := range []string{"outsider", ""} {
		if code, _ := call(p, who, "GET", "/orgs/alpha/known-players", ""); code < 400 {
			t.Errorf("%q asked for alpha's players: %d", who, code)
		}
		if code, _ := call(p, who, "GET", "/orgs/alpha/known-players/Ada", ""); code < 400 {
			t.Errorf("%q checked a name in alpha: %d", who, code)
		}
	}

	// Read again only after a while: a player who joins meanwhile is
	// known once it is read again.
	writeFile(t, sc, userCache, `[{"name":"Zed","uuid":"12121212-1212-1212-1212-121212121212"}]`)
	if _, got := knownNames(t, p, "viewer", "alpha"); got != want {
		t.Errorf("read again at once: %s", got)
	}
	p.srv.joined.mu.Lock()
	p.srv.joined.servers[p.srv.Namespace("alpha")+"/world"].at = p.srv.joined.servers[p.srv.Namespace("alpha")+"/world"].at.Add(-joinedFor)
	p.srv.joined.mu.Unlock()
	// The answer after it is old is the one before, read again behind it.
	knownNames(t, p, "viewer", "alpha")
	waitFor(t, "Zed known, read again", func() bool {
		_, got := knownNames(t, p, "viewer", "alpha")
		return strings.Contains(got, "Zed") && !strings.Contains(got, "Eve")
	})
}

// A name is checked against the players the organization knows first, then
// with Mojang: found, nobody's, or not answered.
func TestCheckPlayerName(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()
	m := newMojangAccounts("Notch")
	p.srv.catalog.http.Transport = m
	if err := p.srv.Store.AddMinecraftAccount(ctx, p.users["operator"].ID, &store.MinecraftAccount{UUID: strings.Repeat("a", 32), Name: "Ada"}, true); err != nil {
		t.Fatal(err)
	}
	check := func(name string) (int, knownPlayer) {
		t.Helper()
		code, body := call(p, "viewer", "GET", "/orgs/alpha/known-players/"+name, "")
		var out knownPlayer
		if code == http.StatusOK {
			if err := json.Unmarshal([]byte(body), &out); err != nil {
				t.Fatal(err)
			}
		}
		return code, out
	}

	if code, got := check("ada"); code != http.StatusOK || got.Name != "Ada" || got.UUID != strings.Repeat("a", 32) {
		t.Errorf("a member: %d %+v", code, got)
	}
	if asked := m.lookups(); len(asked) != 0 {
		t.Errorf("asked Mojang about a known player: %v", asked)
	}
	if code, got := check("notch"); code != http.StatusOK || got.Name != "Notch" || got.UUID != m.known["notch"] {
		t.Errorf("from Mojang: %d %+v", code, got)
	}
	// Looked up a moment ago: not asked again.
	m.lookups()
	if code, _ := check("NOTCH"); code != http.StatusOK || len(m.lookups()) != 0 {
		t.Errorf("asked again: %d", code)
	}
	if code, _ := check("Herobrine"); code != http.StatusNotFound {
		t.Errorf("nobody's name: %d", code)
	}
	if code, _ := check("not%20a%20name"); code != http.StatusBadRequest {
		t.Errorf("not a name: %d", code)
	}
	m.down = true
	if code, _ := check("Dinnerbone"); code != http.StatusBadGateway {
		t.Errorf("Mojang not answering: %d", code)
	}
}

// For the console, the players on a server's whitelist, operators and ban
// list are marked as such, those not known otherwise added; only for
// operators, and only of the organization's own servers.
func TestKnownPlayersOnAServersLists(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()
	if err := p.srv.Store.AddMinecraftAccount(ctx, p.users["operator"].ID, &store.MinecraftAccount{UUID: strings.Repeat("a", 32), Name: "Ada"}, true); err != nil {
		t.Fatal(err)
	}
	sc := filesFrom(t, p, sftp.InMemHandler())
	writeFile(t, sc, userCache, `[{"name":"Eve","uuid":"eeeeeeee-eeee-eeee-eeee-eeeeeeeeeeee"}]`)
	writeFile(t, sc, "whitelist.json", `[{"name":"Eve","uuid":"eeeeeeee-eeee-eeee-eeee-eeeeeeeeeeee"},{"name":"Ada","uuid":"aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"}]`)
	writeFile(t, sc, "ops.json", `[{"name":"Ada","uuid":"aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa","level":4}]`)
	writeFile(t, sc, "banned-players.json", `[{"name":"Mallory","uuid":"99999999-9999-9999-9999-999999999999","reason":"griefing"}]`)
	p.addServer("beta", "hidden", "play.beta.example")

	code, body := call(p, "operator", "GET", "/orgs/alpha/known-players?server=world", "")
	var players []knownPlayer
	if err := json.Unmarshal([]byte(body), &players); code != http.StatusOK || err != nil {
		t.Fatalf("%d %s", code, body)
	}
	var got []string
	for _, pl := range players {
		got = append(got, pl.Name+":"+strings.Join(pl.Lists, ","))
	}
	if want := "Ada:whitelist,ops Eve:whitelist Mallory:banned"; strings.Join(got, " ") != want {
		t.Errorf("got %s, want %s", strings.Join(got, " "), want)
	}
	// Without a server, no lists.
	if _, got := knownNames(t, p, "viewer", "alpha"); got != "Ada Eve" {
		t.Errorf("without a server: %s", got)
	}
	if code, _ := call(p, "viewer", "GET", "/orgs/alpha/known-players?server=world", ""); code != http.StatusForbidden {
		t.Errorf("a viewer asking for a server's lists: %d", code)
	}
	if code, _ := call(p, "operator", "GET", "/orgs/alpha/known-players?server=hidden", ""); code != http.StatusNotFound {
		t.Errorf("another organization's server: %d", code)
	}
}
