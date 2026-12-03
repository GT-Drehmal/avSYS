package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/controller"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// startGame stands in for the controller starting server world's game: its
// pod, with the game in it and the settings it started with noted. game
// false is a pod with only the workspace, as a stopped server has.
func startGame(t *testing.T, p *panel, game bool) {
	t.Helper()
	ctx := context.Background()
	mc := p.server("world")
	mc.Spec.State = avsysv1.StateRunning
	if !game {
		mc.Spec.State = avsysv1.StateStopped
	}
	if err := p.srv.Client.Update(ctx, mc); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: mc.Namespace, Name: mc.Name, UID: "pod-1"},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: controller.WorkspaceContainer}}}}
	if game {
		pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{Name: controller.MinecraftContainer})
	}
	controller.NoteStartedWith(pod, &mc.Spec)
	_ = p.srv.Client.Delete(ctx, &corev1.Pod{ObjectMeta: pod.ObjectMeta})
	if err := p.srv.Client.Create(ctx, pod); err != nil {
		t.Fatal(err)
	}
	if game {
		p.setPhase("alpha", "world", avsysv1.PhaseRunning)
	} else {
		p.setPhase("alpha", "world", avsysv1.PhaseStopped)
	}
}

// Discard puts what waits for a restart back as the running game started
// with it, through the same change of settings as any other: by admins and
// up, logged. Only what waits is put back; content, whose files changed
// already, and a picture, stay waiting.
func TestDiscardPendingChanges(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()
	change := func(spec string) {
		t.Helper()
		if code, out := p.call("admin", "PATCH", "/orgs/alpha/servers/world", `{"spec":`+spec+`}`); code != http.StatusOK {
			t.Fatalf("PATCH %s: %d %v", spec, code, out)
		}
	}
	discard := func(who string, want int) map[string]any {
		t.Helper()
		code, out := p.call(who, "POST", "/orgs/alpha/servers/world/discard", "")
		if code != want {
			t.Fatalf("discard as %s: %d %v, want %d", who, code, out, want)
		}
		return out
	}

	// Stopped: nothing waits, nothing to discard.
	startGame(t, p, false)
	change(`{"resources":{"memory":"6Gi"}}`)
	discard("admin", http.StatusConflict)
	if got := p.server("world").Spec.Resources.Memory.String(); got != "6Gi" {
		t.Errorf("memory %s after a discard on a stopped server", got)
	}

	// Running, started with 6Gi and no properties.
	startGame(t, p, true)
	discard("admin", http.StatusConflict)
	change(`{"resources":{"memory":"8Gi"},"properties":{"motd":"new","pvp":"false"},"displayName":"Renamed"}`)

	// Who may: as for settings.
	discard("operator", http.StatusForbidden)
	discard("viewer", http.StatusForbidden)
	got := discard("admin", http.StatusOK)
	spec, _ := got["spec"].(map[string]any)
	if res, _ := spec["resources"].(map[string]any); res["memory"] != "6Gi" {
		t.Errorf("answered with memory %v, want 6Gi", res["memory"])
	}
	mc := p.server("world")
	if mc.Spec.Resources.Memory.String() != "6Gi" || len(mc.Spec.Properties) != 0 {
		t.Errorf("memory %s, properties %v: not put back", mc.Spec.Resources.Memory.String(), mc.Spec.Properties)
	}
	// Its name waited for nothing: it stays.
	if mc.Spec.DisplayName != "Renamed" {
		t.Errorf("its name put back to %q", mc.Spec.DisplayName)
	}
	// Logged as what it is.
	org, _ := p.srv.Store.OrgBySlug(ctx, "alpha")
	log, err := p.srv.Store.ServerActivity(ctx, org.ID, "world", time.Time{}, []string{"server."}, 50)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(log, func(a store.Activity) bool {
		return a.Action == "server.discard" && a.User != nil && a.User.Username == "admin"
	}) {
		t.Error("the discard is not in the activity log")
	}
	// Once put back, nothing is left to discard.
	discard("admin", http.StatusConflict)

	// Content added waits, and stays: its file may be there already.
	mc = p.server("world")
	mc.Spec.Mods = []avsysv1.ContentRef{{Source: avsysv1.SourceUpload, Kind: avsysv1.KindMod, Project: "Own.jar"}}
	if err := p.srv.Client.Update(ctx, mc); err != nil {
		t.Fatal(err)
	}
	discard("admin", http.StatusConflict)
	if n := len(p.server("world").Spec.Mods); n != 1 {
		t.Errorf("%d mods after a discard of content alone", n)
	}
	// With memory besides, memory goes back and the content stays.
	change(`{"resources":{"memory":"8Gi"}}`)
	discard("admin", http.StatusOK)
	if mc := p.server("world"); mc.Spec.Resources.Memory.String() != "6Gi" || len(mc.Spec.Mods) != 1 {
		t.Errorf("memory %s, %d mods: want memory back, content kept", mc.Spec.Resources.Memory.String(), len(mc.Spec.Mods))
	}

	// A picture changed under the game is no setting: with nothing else
	// waiting there is nothing to discard, and with memory, memory goes
	// back and the picture still waits.
	startGame(t, p, true)
	mc = p.server("world")
	mc.Annotations = map[string]string{avsysv1.AnnotationPictureChanged: "pod-1/0"}
	if err := p.srv.Client.Update(ctx, mc); err != nil {
		t.Fatal(err)
	}
	discard("admin", http.StatusConflict)
	change(`{"resources":{"memory":"8Gi"}}`)
	discard("admin", http.StatusOK)
	if mc := p.server("world"); mc.Spec.Resources.Memory.String() != "6Gi" || mc.Annotations[avsysv1.AnnotationPictureChanged] != "pod-1/0" {
		t.Errorf("memory %s, picture noted %q", mc.Spec.Resources.Memory.String(), mc.Annotations[avsysv1.AnnotationPictureChanged])
	}

	// A pod made before settings were noted on it: nothing known to put back.
	pod := &corev1.Pod{}
	if err := p.srv.Client.Get(ctx, client.ObjectKeyFromObject(mc), pod); err != nil {
		t.Fatal(err)
	}
	pod.Annotations = nil
	if err := p.srv.Client.Update(ctx, pod); err != nil {
		t.Fatal(err)
	}
	change(`{"resources":{"memory":"8Gi"}}`)
	discard("admin", http.StatusConflict)
}

// A loader build kept through a change of version is named in what a
// discard sends: left out, it would go with the version put back.
func TestDiscardPatchKeepsTheLoaderBuild(t *testing.T) {
	back := avsysv1.MinecraftServerSpec{Version: "1.21.4", Loader: avsysv1.LoaderFabric, LoaderVersion: "0.16.10"}
	now := back
	now.Version = "1.21.5"
	patch, err := discardPatch(&now, &back)
	if err != nil {
		t.Fatal(err)
	}
	var named map[string]any
	if err := json.Unmarshal(patch, &named); err != nil {
		t.Fatal(err)
	}
	if named["version"] != "1.21.4" || named["loaderVersion"] != "0.16.10" {
		t.Errorf("patch %s", patch)
	}
	// Nothing of the software changed: nothing of it is named.
	now = back
	now.JVM.ExtraFlags = "-XX:+UseZGC"
	if patch, _ := discardPatch(&now, &back); strings.Contains(string(patch), "loaderVersion") {
		t.Errorf("patch %s", patch)
	}
}
