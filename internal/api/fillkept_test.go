package api

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// asleepWithLists makes world a sleeping server whose settings name
// SkyLegoMan and Stranger, and whose files have SkyLegoMan on the game's
// lists with the account Mojang now calls SkySoulstice. It answers the
// account and world's files.
func asleepWithLists(t *testing.T, p *panel, m *mojangAccounts) (string, *sftp.Client) {
	t.Helper()
	sky := dashedUUID(m.known["skysoulstice"])
	sc := filesFrom(t, p, sftp.InMemHandler())
	for _, file := range []string{"whitelist.json", "ops.json"} {
		if err := writeListFile(sc, dataRoot+"/"+file, []map[string]any{{"uuid": sky, "name": "SkyLegoMan"}}); err != nil {
			t.Fatal(err)
		}
	}
	put(t, sc, dataRoot+"/server.properties", "online-mode=true\n")
	changeWorld(t, p, func(mc *avsysv1.MinecraftServer) {
		mc.Spec.Whitelist = []string{"SkyLegoMan", "Stranger"}
		mc.Spec.Ops = []string{"SkyLegoMan"}
		mc.Spec.PlayerUUIDs = nil
		if mc.Annotations == nil {
			mc.Annotations = map[string]string{}
		}
		mc.Annotations[avsysv1.AnnotationAsleep] = "true"
	})
	p.setPhase("alpha", "world", avsysv1.PhaseSleeping)
	return sky, sc
}

func allServers(t *testing.T, p *panel) []avsysv1.MinecraftServer {
	t.Helper()
	var all avsysv1.MinecraftServerList
	if err := p.srv.Client.List(context.Background(), &all); err != nil {
		t.Fatal(err)
	}
	return all.Items
}

// A server made before the panel noted players' accounts, asleep, is given
// them from the game's lists in its files, and its names then follow the
// players: SkyLegoMan, now SkySoulstice, is renamed in the same look. A
// name the files do not have is left without one, and never looked up by
// name: it may be someone else's by now.
func TestSleepingServerGetsAccountsFromItsFiles(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()
	m := newMojangAccounts("SkySoulstice", "Stranger")
	p.srv.catalog.http.Transport = m
	sky, _ := asleepWithLists(t, p, m)
	state := world(t, p).Spec.State

	p.srv.opsTick(ctx)
	ops, whitelist, uuids, _ := worldLists(t, p)
	if ops != "SkySoulstice" || whitelist != "SkySoulstice Stranger" {
		t.Errorf("after one look: ops %q, whitelist %q", ops, whitelist)
	}
	if len(uuids) != 1 || uuids["skysoulstice"] != sky {
		t.Errorf("accounts: %v", uuids)
	}
	if asked := m.lookups(); len(asked) != 0 {
		t.Errorf("looked up by name: %v", asked)
	}
	// Still asleep: nothing asked it to start or restart.
	if mc := world(t, p); mc.Annotations[avsysv1.AnnotationAsleep] == "" || mc.Spec.State != state {
		t.Errorf("woken: %s %+v", mc.Spec.State, mc.Annotations)
	}

	// Stranger is not looked for again at once, nor ever by name.
	p.srv.opsTick(ctx)
	if asked := m.lookups(); len(asked) != 0 {
		t.Errorf("looked up by name: %v", asked)
	}
	if _, _, uuids, _ := worldLists(t, p); uuids["stranger"] != "" {
		t.Errorf("Stranger given an account: %v", uuids)
	}
}

// A player not in the files but a member's linked account is given that.
func TestKeptAccountsFromMembers(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()
	m := newMojangAccounts("SkySoulstice")
	p.srv.catalog.http.Transport = m
	asleepWithLists(t, p, m)
	ada := dashedUUID(strings.Repeat("3", 32))
	if err := p.srv.Store.SetMinecraftAccount(ctx, p.users["admin"].ID, &store.MinecraftAccount{UUID: bareUUID(ada), Name: "Ada"}); err != nil {
		t.Fatal(err)
	}
	changeWorld(t, p, func(mc *avsysv1.MinecraftServer) { mc.Spec.Whitelist = append(mc.Spec.Whitelist, "Ada") })
	p.srv.fillKeptUUIDs(ctx, allServers(t, p))
	if _, _, uuids, _ := worldLists(t, p); uuids["ada"] != ada || uuids["skylegoman"] == "" {
		t.Errorf("accounts: %v", uuids)
	}
}

// A server whose game does not go by account, in its settings or in its
// files, is given none; nor is a Bedrock player.
func TestOfflineServersGetNoAccounts(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*avsysv1.MinecraftServer, *sftp.Client)
	}{
		{"settings", func(mc *avsysv1.MinecraftServer, _ *sftp.Client) {
			mc.Spec.Properties = map[string]string{"online-mode": "false"}
		}},
		{"files", func(_ *avsysv1.MinecraftServer, sc *sftp.Client) {
			put(t, sc, dataRoot+"/server.properties", "online-mode=false\n")
		}},
	} {
		p := newPanel(t)
		m := newMojangAccounts("SkySoulstice")
		p.srv.catalog.http.Transport = m
		_, sc := asleepWithLists(t, p, m)
		changeWorld(t, p, func(mc *avsysv1.MinecraftServer) { c.change(mc, sc) })
		p.srv.fillKeptUUIDs(context.Background(), allServers(t, p))
		if _, _, uuids, _ := worldLists(t, p); len(uuids) != 0 {
			t.Errorf("%s: accounts %v", c.name, uuids)
		}
	}

	p := newPanel(t)
	sc := filesFrom(t, p, sftp.InMemHandler())
	floodgate := "00000000-0000-0000-0009-01f64f65c7c3"
	if err := writeListFile(sc, dataRoot+"/whitelist.json", []map[string]any{{"uuid": floodgate, "name": ".Bedrocker"}}); err != nil {
		t.Fatal(err)
	}
	changeWorld(t, p, func(mc *avsysv1.MinecraftServer) { mc.Spec.Whitelist = []string{".Bedrocker"} })
	p.srv.fillKeptUUIDs(context.Background(), allServers(t, p))
	if _, _, uuids, _ := worldLists(t, p); len(uuids) != 0 {
		t.Errorf("Bedrock: accounts %v", uuids)
	}
}

// A change made to the settings while the accounts are filled in is kept:
// what is written goes over the server as it is then. SkyLegoMan, taken
// off meanwhile, is given no account.
func TestKeptAccountsKeepAnEditMeanwhile(t *testing.T) {
	p := newPanel(t)
	m := newMojangAccounts("SkySoulstice")
	p.srv.catalog.http.Transport = m
	asleepWithLists(t, p, m)
	stale := allServers(t, p)
	// Saved between the look's read and its write: the write is refused
	// for it, and made again over it.
	var edited atomic.Bool
	p.srv.Client = interceptor.NewClient(p.srv.Client.(client.WithWatch), interceptor.Funcs{
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			if !edited.Swap(true) {
				mc := &avsysv1.MinecraftServer{}
				if err := c.Get(ctx, client.ObjectKeyFromObject(obj), mc); err != nil {
					return err
				}
				mc.Spec.Whitelist = []string{"Alex"}
				mc.Spec.Ops = nil
				if err := c.Update(ctx, mc); err != nil {
					return err
				}
			}
			return c.Patch(ctx, obj, patch, opts...)
		},
	})
	p.srv.fillKeptUUIDs(context.Background(), stale)
	ops, whitelist, uuids, _ := worldLists(t, p)
	if !edited.Load() || ops != "" || whitelist != "Alex" || len(uuids) != 0 {
		t.Errorf("ops %q, whitelist %q, accounts %v", ops, whitelist, uuids)
	}
}

// A server whose files cannot be reached is given nothing, and looked at
// again soon, not hours later.
func TestKeptAccountsWaitForFiles(t *testing.T) {
	p := newPanel(t)
	changeWorld(t, p, func(mc *avsysv1.MinecraftServer) { mc.Spec.Whitelist = []string{"Steve"} })
	p.srv.fillKeptUUIDs(context.Background(), allServers(t, p))
	if _, _, uuids, _ := worldLists(t, p); len(uuids) != 0 {
		t.Errorf("accounts: %v", uuids)
	}
	next, ok := p.srv.keptFills.Load("mc-alpha/world")
	if !ok || next.(time.Time).After(time.Now().Add(keptFillRetry)) {
		t.Errorf("looked at again at %v", next)
	}
	// Once they can be, it is.
	p.srv.keptFills.Delete("mc-alpha/world")
	sc := filesFrom(t, p, sftp.InMemHandler())
	steve := dashedUUID(strings.Repeat("5", 32))
	if err := writeListFile(sc, dataRoot+"/whitelist.json", []map[string]any{{"uuid": steve, "name": "Steve"}}); err != nil {
		t.Fatal(err)
	}
	p.srv.fillKeptUUIDs(context.Background(), allServers(t, p))
	if _, _, uuids, _ := worldLists(t, p); !slices.Equal([]string{uuids["steve"]}, []string{steve}) {
		t.Errorf("accounts: %v", uuids)
	}
}
