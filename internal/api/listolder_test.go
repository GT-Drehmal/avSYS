package api

import (
	"context"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
)

// Servers made before the panel listed what content needs are moved to it
// by the panel: those not running, each noted in its activity; a running
// one once it stops; one Modrinth cannot answer for left as it is and tried
// again later. Nothing else is touched, and nothing is moved twice.
func TestListingOlderServers(t *testing.T) {
	p := newPanel(t)
	m := harpyModrinth(t, p)
	ctx := context.Background()
	entry := func(project, version, title string) avsysv1.ContentRef {
		return avsysv1.ContentRef{Source: avsysv1.SourceModrinth, Kind: avsysv1.KindMod, Project: project, Version: version, Title: title, Java: 21}
	}
	kins := entry("PKINS", "vKINS", "Kinswathe")
	older := func(name string, state avsysv1.DesiredState, phase avsysv1.Phase, env string, mods ...avsysv1.ContentRef) {
		t.Helper()
		spec := avsysv1.MinecraftServerSpec{EULA: true, Loader: avsysv1.LoaderFabric, Version: "1.21.1", State: state, Mods: mods}
		if env != "" {
			spec.Env = []corev1.EnvVar{{Name: "MODRINTH_DOWNLOAD_DEPENDENCIES", Value: env}}
		}
		mc := &avsysv1.MinecraftServer{ObjectMeta: metav1.ObjectMeta{Namespace: p.srv.Namespace("alpha"), Name: name}, Spec: spec}
		p.srv.applyDefaults("alpha", name, &mc.Spec)
		if err := p.srv.Client.Create(ctx, mc); err != nil {
			t.Fatal(err)
		}
		p.setPhase("alpha", name, phase)
	}
	fork := avsysv1.ContentRef{Source: avsysv1.SourceUpload, Kind: avsysv1.KindMod, Project: "wathe-fork.jar", Title: "wathe-fork.jar", Provides: []string{"wathe"}}
	stopped, running := avsysv1.StateStopped, avsysv1.StateRunning
	org, err := p.srv.Store.OrgBySlug(ctx, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	noted := func(name string) []string {
		t.Helper()
		list, err := p.srv.Store.ServerActivity(ctx, org.ID, name, time.Time{}, []string{"content.dependencies"}, 10)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range list {
			if e.User != nil {
				t.Errorf("%s: noted as done by %s", name, e.User.Username)
			}
			out = append(out, e.Detail)
		}
		return out
	}
	moved := func(name string) {
		t.Helper()
		mc := p.serverOf(name)
		if !mc.Spec.DependenciesListed || len(mc.Spec.Env) != 0 {
			t.Errorf("%s not moved: %v %v", name, mc.Spec.DependenciesListed, mc.Spec.Env)
		}
	}

	// Modrinth not answering: nothing changes, and it is not tried again
	// until its retry is due.
	now := time.Now()
	older("down", stopped, avsysv1.PhaseStopped, "", kins)
	m.down = []string{""}
	p.srv.listOlderRound(ctx, now)
	if mc := p.serverOf("down"); mc.Spec.DependenciesListed || len(mc.Spec.Mods) != 1 || len(noted("down")) != 0 {
		t.Fatalf("changed while Modrinth is down: %v %q", mc.Spec.DependenciesListed, listing(&mc.Spec))
	}
	m.down = nil

	// Harpy Express as it is on pc, with the workaround in its env.
	older("harpy", stopped, avsysv1.PhaseStopped, "none", kins, entry("PSHOOT", "vSHOOT", "Shooter Punishments"), fork)
	older("plain", stopped, avsysv1.PhaseStopped, "required", kins)
	older("asleep", running, avsysv1.PhaseSleeping, "", kins)
	older("running", running, avsysv1.PhaseRunning, "", kins)
	older("starting", running, avsysv1.PhaseStopped, "", kins)
	// Never touched: a modpack's, one without Modrinth content, one whose
	// env asks the image for more than the panel lists, a new one.
	older("pack", stopped, avsysv1.PhaseStopped, "", kins)
	pack := p.serverOf("pack")
	pack.Spec.Modpack = &avsysv1.ModpackSpec{Source: avsysv1.SourceModrinth, Project: "PPACK", Version: "v1"}
	if err := p.srv.Client.Update(ctx, pack); err != nil {
		t.Fatal(err)
	}
	older("vanilla", stopped, avsysv1.PhaseStopped, "", fork)
	older("optional", stopped, avsysv1.PhaseStopped, "optional", kins)
	if code, msg := p.do("owner", "POST", "/orgs/alpha/servers", `{"name":"new","spec":{"eula":true,"loader":"fabric","version":"1.21.1","state":"Stopped","mods":[{"source":"modrinth","kind":"mod","project":"PKINS","version":"vKINS"}]}}`); code != 201 {
		t.Fatalf("new: %d %s", code, msg)
	}
	untouched := map[string]string{}
	for _, name := range []string{"down", "running", "starting", "pack", "vanilla", "optional", "new"} {
		untouched[name] = p.serverOf(name).ResourceVersion
	}
	same := func() {
		t.Helper()
		for name, version := range untouched {
			if p.serverOf(name).ResourceVersion != version {
				t.Errorf("%s was changed", name)
			}
			if got := noted(name); len(got) != 0 {
				t.Errorf("%s noted: %q", name, got)
			}
		}
	}

	p.srv.listOlderRound(ctx, now)
	moved("harpy")
	wantListing(t, "harpy", &p.serverOf("harpy").Spec, "PKINS@vKINS", "PSHOOT@vSHOOT", "wathe-fork.jar <= PKINS")
	if got := noted("harpy"); len(got) != 1 || got[0] != "" {
		t.Errorf("harpy noted: %q", got)
	}
	moved("plain")
	wantListing(t, "plain", &p.serverOf("plain").Spec, "PKINS@vKINS", "PWATHE@vWATHE1 <- PKINS", "PRATA@vRATA <- PWATHE")
	if got := noted("plain"); len(got) != 1 || got[0] != "Wathe, Ratatouille" {
		t.Errorf("plain noted: %q", got)
	}
	moved("asleep")
	same()

	// Its retry due, the one Modrinth did not answer for is moved.
	p.srv.listOlderRound(ctx, now.Add(listOlderRetry))
	moved("down")
	delete(untouched, "down")

	// The running one is moved once it has stopped.
	stop := p.serverOf("running")
	stop.Spec.State = avsysv1.StateStopped
	if err := p.srv.Client.Update(ctx, stop); err != nil {
		t.Fatal(err)
	}
	p.setPhase("alpha", "running", avsysv1.PhaseStopped)
	delete(untouched, "running")
	p.srv.listOlderRound(ctx, now.Add(listOlderRetry))
	moved("running")
	same()

	// Again, as a panel started anew does: nothing more.
	p.srv.olderTries.Clear()
	before := p.serverOf("plain").ResourceVersion
	p.srv.listOlderRound(ctx, now.Add(2*listOlderRetry))
	if p.serverOf("plain").ResourceVersion != before || len(noted("plain")) != 1 {
		t.Error("moved twice")
	}
	same()
}
