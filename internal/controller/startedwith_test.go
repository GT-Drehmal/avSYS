package controller

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
)

// A pod notes the settings it was made with, and they are read back as
// they were.
func TestStartedWithRoundTrip(t *testing.T) {
	mc := server(func(mc *avsysv1.MinecraftServer) {
		mc.Spec.Properties = map[string]string{"motd": "hello"}
		mc.Spec.Mods = []avsysv1.ContentRef{{Source: avsysv1.SourceModrinth, Kind: avsysv1.KindMod, Project: "P1", Version: "V1"}}
	})
	got, ok := StartedWith(buildPod(mc, Config{}))
	if !ok {
		t.Fatal("no settings noted on the pod")
	}
	if got.Properties["motd"] != "hello" || len(got.Mods) != 1 || got.Mods[0].Project != "P1" || got.Resources.Memory.String() != "4Gi" {
		t.Errorf("read back %+v", got)
	}
	if _, ok := StartedWith(&corev1.Pod{}); ok {
		t.Error("a pod with no note read as having one")
	}
	if _, ok := StartedWith(&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{annotationStartedWith: "not base64!"}}}); ok {
		t.Error("a note that cannot be read read as one")
	}
	// Settings too large to note on the pod are not: the pod is made all
	// the same.
	huge := server(func(mc *avsysv1.MinecraftServer) {
		for i := range 4000 {
			mc.Spec.Mods = append(mc.Spec.Mods, avsysv1.ContentRef{Source: avsysv1.SourceURL, Project: "https://example.org/" + strings.Repeat(string(rune('a'+i%26)), 10) + randomish(i)})
		}
	})
	if pod := buildPod(huge, Config{}); pod.Annotations[annotationStartedWith] != "" {
		t.Errorf("noted %d bytes of settings", len(pod.Annotations[annotationStartedWith]))
	}
}

// randomish is text that compresses badly, unlike the same text again.
func randomish(i int) string {
	var b strings.Builder
	x := uint32(i*2654435761 + 1)
	for range 40 {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		b.WriteByte("abcdefghijklmnopqrstuvwxyz0123456789"[x%36])
	}
	return b.String()
}

// Only a change of a server's own settings waits for a restart. A pod made
// by an earlier panel, which made pods a little differently (other images,
// other environment), with the same settings, is not said to: it is
// outdated, and made again at the next restart. A change of settings
// still waits, upgraded panel or not.
func TestPanelUpgradeIsNotPending(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := avsysv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	ready := corev1.ContainerStatus{Name: MinecraftContainer, Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(time.Now().Add(-time.Hour))}}}
	before := Config{WorkspaceImage: "ghcr.io/gt-drehmal/avsys-workspace:1.0.0", PackURL: "https://old.example"}
	after := Config{WorkspaceImage: "ghcr.io/gt-drehmal/avsys-workspace:1.1.0", PackURL: "https://new.example"}
	// What an earlier panel did differently, besides its images.
	olderBuild := func(pod *corev1.Pod) {
		pod.Spec.Containers[0].Env = append(pod.Spec.Containers[0].Env, corev1.EnvVar{Name: "FROM_AN_OLDER_PANEL", Value: "1"})
		pod.Annotations[annotationSpecHash] = "older"
	}
	notNoted := func(pod *corev1.Pod) {
		olderBuild(pod)
		delete(pod.Annotations, annotationStartedWith)
	}
	memory := func(mc *avsysv1.MinecraftServer) { mc.Spec.Resources.Memory = resource.MustParse("6Gi") }
	mods := func(mc *avsysv1.MinecraftServer) {
		mc.Spec.Mods = append(mc.Spec.Mods, avsysv1.ContentRef{Source: avsysv1.SourceModrinth, Kind: avsysv1.KindMod, Project: "lithium"})
	}
	property := func(mc *avsysv1.MinecraftServer) { mc.Spec.Properties = map[string]string{"motd": "changed"} }
	name := func(mc *avsysv1.MinecraftServer) { mc.Spec.DisplayName = "Survival!" }
	// Given to the running game as they change.
	lists := func(mc *avsysv1.MinecraftServer) {
		mc.Spec.Ops = []string{"Steve"}
		mc.Spec.Whitelist = []string{"Steve", "Alex"}
	}
	for _, c := range []struct {
		name     string
		cfg      Config
		pod      func(*corev1.Pod)
		change   func(*avsysv1.MinecraftServer)
		pending  bool
		outdated bool
	}{
		{"nothing changed", before, nil, nil, false, false},
		{"panel upgraded: other images", after, nil, nil, false, true},
		{"panel upgraded: pod made differently", before, olderBuild, nil, false, true},
		{"memory changed", before, nil, memory, true, true},
		{"content added", before, nil, mods, true, true},
		{"a property changed", before, nil, property, true, true},
		{"panel upgraded and memory changed", after, olderBuild, memory, true, true},
		{"panel upgraded and content added", after, nil, mods, true, true},
		{"only its name changed", before, nil, name, false, false},
		{"panel upgraded and only its name changed", after, nil, name, false, true},
		{"operators and whitelist changed", before, nil, lists, false, true},
		// Made before pods noted their settings, by the panel before the
		// one that does: as when the panel that does is installed.
		{"made before settings were noted", after, notNoted, nil, false, true},
		{"made before settings were noted, then changed", after, notNoted, memory, false, true},
	} {
		pod := buildPod(server(nil), before)
		pod.Status.ContainerStatuses = []corev1.ContainerStatus{ready}
		if c.pod != nil {
			c.pod(pod)
		}
		mc := server(c.change)
		cl := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&avsysv1.MinecraftServer{}).WithObjects(mc, pod).Build()
		r := &Reconciler{Client: cl, Reader: cl, Scheme: scheme, Config: c.cfg}
		got, pending, outdated, _, err := r.ensurePod(context.Background(), mc)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !got.DeletionTimestamp.IsZero() {
			t.Errorf("%s: a running game's pod was replaced", c.name)
		}
		if pending != c.pending {
			t.Errorf("%s: pending restart %v, want %v", c.name, pending, c.pending)
		}
		if outdated != c.outdated {
			t.Errorf("%s: outdated %v, want %v", c.name, outdated, c.outdated)
		}
		// As the server's status says it.
		if err := r.updateStatus(context.Background(), mc, got, &corev1.Service{}, nil, pending, outdated, nil); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		now := &avsysv1.MinecraftServer{}
		if err := cl.Get(context.Background(), client.ObjectKeyFromObject(mc), now); err != nil {
			t.Fatal(err)
		}
		if now.Status.PendingRestart != c.pending || now.Status.Outdated != c.outdated {
			t.Errorf("%s: status says pending %v, outdated %v", c.name, now.Status.PendingRestart, now.Status.Outdated)
		}
	}
}

// A pod with no game in it, as a stopped server's, is made again as soon
// as the panel would make it differently: nothing is lost by it.
func TestUpgradeRemakesStoppedServersPod(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := avsysv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	stopped := func(mc *avsysv1.MinecraftServer) { mc.Spec.State = avsysv1.StateStopped }
	pod := buildPod(server(stopped), Config{WorkspaceImage: "workspace:1.0.0"})
	mc := server(stopped)
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(mc, pod).Build()
	r := &Reconciler{Client: cl, Reader: cl, Scheme: scheme, Config: Config{WorkspaceImage: "workspace:1.1.0"}}
	got, pending, _, _, err := r.ensurePod(context.Background(), mc)
	if err != nil {
		t.Fatal(err)
	}
	if got.DeletionTimestamp.IsZero() || pending {
		t.Errorf("replaced %v, pending %v; want it replaced, nothing pending", !got.DeletionTimestamp.IsZero(), pending)
	}
}

// Content taken into a server's list from its own files is noted as what
// its pod runs: no change to restart for, and no reason to make the pod
// again, unless the panel would make it differently.
func TestSettledPodOutdatedOnlyByPanel(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := avsysv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	ready := corev1.ContainerStatus{Name: MinecraftContainer, Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(time.Now().Add(-time.Hour))}}}
	before := Config{WorkspaceImage: "workspace:1.0.0"}
	for _, c := range []struct {
		name     string
		cfg      Config
		outdated bool
	}{
		{"same panel", before, false},
		{"panel upgraded", Config{WorkspaceImage: "workspace:1.1.0"}, true},
	} {
		pod := buildPod(server(nil), before)
		pod.UID = "pod-1"
		pod.Status.ContainerStatuses = []corev1.ContainerStatus{ready}
		mc := server(func(mc *avsysv1.MinecraftServer) {
			mc.Spec.Mods = []avsysv1.ContentRef{{Source: avsysv1.SourceModrinth, Kind: avsysv1.KindMod, Project: "P1", Version: "V1"}}
			mc.Generation = 3
			mc.Annotations = map[string]string{avsysv1.AnnotationSettled: "pod-1@3"}
		})
		cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(mc, pod).Build()
		r := &Reconciler{Client: cl, Reader: cl, Scheme: scheme, Config: c.cfg}
		_, pending, outdated, _, err := r.ensurePod(context.Background(), mc)
		if err != nil {
			t.Fatal(err)
		}
		if pending || outdated != c.outdated {
			t.Errorf("%s: pending %v, outdated %v; want outdated %v", c.name, pending, outdated, c.outdated)
		}
	}
}

// Discard puts back, as the game started with them, the settings that wait
// for a restart, and only those: not a change the game takes without one,
// not content, whose files changed already, nor the software its content
// is pinned to, nor a resource pack uploaded since.
func TestDiscard(t *testing.T) {
	sha := func(c byte) string { return strings.Repeat(string(c), 40) }
	uploaded := func(c byte) *avsysv1.ResourcePackSpec {
		return &avsysv1.ResourcePackSpec{URL: "https://panel.example/packs/" + sha(c) + ".zip", SHA1: sha(c), Uploaded: &avsysv1.UploadedPack{Name: "p.zip", Size: 1}}
	}
	lithium := avsysv1.ContentRef{Source: avsysv1.SourceModrinth, Kind: avsysv1.KindMod, Project: "lithium", Version: "a"}
	for _, c := range []struct {
		name    string
		started func(*avsysv1.MinecraftServer)
		now     func(*avsysv1.MinecraftServer)
		back    []string
		check   func(*testing.T, avsysv1.MinecraftServerSpec)
	}{
		{"nothing changed", nil, nil, nil, nil},
		{"memory, properties and its name", nil, func(mc *avsysv1.MinecraftServer) {
			mc.Spec.Resources.Memory = resource.MustParse("6Gi")
			mc.Spec.Properties = map[string]string{"motd": "new"}
			mc.Spec.DisplayName = "New name"
		}, []string{"properties", "resources"}, func(t *testing.T, spec avsysv1.MinecraftServerSpec) {
			if spec.Resources.Memory.String() != "4Gi" || spec.Properties != nil {
				t.Errorf("memory %s, properties %v: not put back", spec.Resources.Memory.String(), spec.Properties)
			}
			if spec.DisplayName != "New name" {
				t.Errorf("its name, which waits for nothing, put back to %q", spec.DisplayName)
			}
		}},
		{"a property taken off", func(mc *avsysv1.MinecraftServer) {
			mc.Spec.Properties = map[string]string{"motd": "old", "pvp": "false"}
		},
			func(mc *avsysv1.MinecraftServer) { mc.Spec.Properties = map[string]string{"motd": "old"} }, []string{"properties"},
			func(t *testing.T, spec avsysv1.MinecraftServerSpec) {
				if spec.Properties["pvp"] != "false" {
					t.Errorf("properties %v", spec.Properties)
				}
			}},
		{"JVM flags", nil, func(mc *avsysv1.MinecraftServer) { mc.Spec.JVM.ExtraFlags = "-XX:+UseZGC" }, []string{"jvm"}, nil},
		{"content added", nil, func(mc *avsysv1.MinecraftServer) { mc.Spec.Mods = []avsysv1.ContentRef{lithium} }, nil, nil},
		{"content added, and memory", nil, func(mc *avsysv1.MinecraftServer) {
			mc.Spec.Mods = []avsysv1.ContentRef{lithium}
			mc.Spec.Resources.Memory = resource.MustParse("6Gi")
		}, []string{"resources"}, func(t *testing.T, spec avsysv1.MinecraftServerSpec) {
			if len(spec.Mods) != 1 {
				t.Errorf("content put back: %v", spec.Mods)
			}
		}},
		{"the version, with no content", nil, func(mc *avsysv1.MinecraftServer) { mc.Spec.Version, mc.Spec.GameJava = "1.21.5", 21 }, []string{"version", "gameJava"},
			func(t *testing.T, spec avsysv1.MinecraftServerSpec) {
				if spec.Version != "1.21.4" || spec.GameJava != 0 {
					t.Errorf("version %s, Java %d", spec.Version, spec.GameJava)
				}
			}},
		{"the version, its content pinned again for it", func(mc *avsysv1.MinecraftServer) { mc.Spec.Mods = []avsysv1.ContentRef{lithium} }, func(mc *avsysv1.MinecraftServer) {
			mc.Spec.Version = "1.21.5"
			mc.Spec.Mods = []avsysv1.ContentRef{{Source: avsysv1.SourceModrinth, Kind: avsysv1.KindMod, Project: "lithium", Version: "b"}}
		}, nil, nil},
		{"a pack uploaded since", nil, func(mc *avsysv1.MinecraftServer) { mc.Spec.ResourcePack = uploaded('a') }, nil, nil},
		{"another pack uploaded in place of one", func(mc *avsysv1.MinecraftServer) { mc.Spec.ResourcePack = uploaded('a') },
			func(mc *avsysv1.MinecraftServer) { mc.Spec.ResourcePack = uploaded('b') }, nil, nil},
		{"the uploaded pack made required", func(mc *avsysv1.MinecraftServer) { mc.Spec.ResourcePack = uploaded('a') }, func(mc *avsysv1.MinecraftServer) {
			mc.Spec.ResourcePack = uploaded('a')
			mc.Spec.ResourcePack.Enforce = true
		}, []string{"resourcePack"}, nil},
		// Given to the game as they changed: nothing of theirs waits.
		{"operators and whitelist, and memory", func(mc *avsysv1.MinecraftServer) { mc.Spec.Ops = []string{"Steve"} }, func(mc *avsysv1.MinecraftServer) {
			mc.Spec.Ops, mc.Spec.Whitelist = nil, []string{"Alex"}
			mc.Spec.Resources.Memory = resource.MustParse("6Gi")
		}, []string{"resources"}, func(t *testing.T, spec avsysv1.MinecraftServerSpec) {
			if len(spec.Ops) != 0 || len(spec.Whitelist) != 1 {
				t.Errorf("operators %v, whitelist %v put back", spec.Ops, spec.Whitelist)
			}
		}},
		{"an extra port", nil, func(mc *avsysv1.MinecraftServer) {
			mc.Spec.Ports = []avsysv1.ExtraPort{{Name: "voice", Port: 24454, Protocol: corev1.ProtocolUDP, For: "simple-voice-chat"}}
		}, []string{"ports"}, nil},
		// Opened for content added since, which stays: so do they.
		{"content added with its port", nil, func(mc *avsysv1.MinecraftServer) {
			mc.Spec.Mods = []avsysv1.ContentRef{lithium}
			mc.Spec.Ports = []avsysv1.ExtraPort{{Name: "voice", Port: 24454, Protocol: corev1.ProtocolUDP, For: "simple-voice-chat"}}
		}, nil, nil},
		// Set by the panel to the version the game runs: no change of anyone's.
		{"Latest set to the version it runs, and memory", func(mc *avsysv1.MinecraftServer) { mc.Spec.Version = "LATEST" }, func(mc *avsysv1.MinecraftServer) {
			mc.Spec.Version, mc.Status.Version = "1.21.4", "1.21.4"
			mc.Spec.Resources.Memory = resource.MustParse("6Gi")
		}, []string{"resources"}, func(t *testing.T, spec avsysv1.MinecraftServerSpec) {
			if spec.Version != "1.21.4" {
				t.Errorf("version put back to %s", spec.Version)
			}
		}},
	} {
		was := server(c.started)
		mc := server(func(mc *avsysv1.MinecraftServer) {
			if c.started != nil {
				c.started(mc)
			}
			if c.now != nil {
				c.now(mc)
			}
		})
		pod := buildPod(was, Config{})
		started, ok := StartedWith(pod)
		if !ok {
			t.Fatalf("%s: no settings noted", c.name)
		}
		back, names := Discard(started, mc, Config{})
		if strings.Join(names, ",") != strings.Join(c.back, ",") {
			t.Errorf("%s: put back %v, want %v", c.name, names, c.back)
		}
		if c.check != nil {
			c.check(t, back)
		}
		// What is put back waits no more: where all of it could be, the game
		// would start as it did.
		if len(names) > 0 {
			after := mc.DeepCopy()
			after.Spec = back
			whole := !strings.Contains(c.name, "content added") && !strings.HasPrefix(c.name, "Latest") && !strings.HasPrefix(c.name, "operators")
			if whole && podHash(after, Config{}) != podHash(was, Config{}) {
				t.Errorf("%s: still differs from how it started", c.name)
			}
		}
		// As the status says it, while it waits.
		if got := discardable(pod, mc, true, Config{}); strings.Join(got, ",") != strings.Join(c.back, ",") {
			t.Errorf("%s: discardable %v", c.name, got)
		}
		if got := discardable(pod, mc, false, Config{}); got != nil {
			t.Errorf("%s: discardable %v with nothing waiting", c.name, got)
		}
	}
}

// A server made before launch flags were settings has them in its
// environment. Saving its Settings moves them into its JVM flags, which
// Discard puts back with the environment, as one: the flags back, and
// not one without the other, which would leave a change waiting and lose
// the flags at the next start.
func TestDiscardPutsLegacyLaunchFlagsBack(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := avsysv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	on := true
	// Started with its flags in its environment, as made before.
	legacy := server(func(mc *avsysv1.MinecraftServer) {
		mc.Spec.Env = []corev1.EnvVar{{Name: "USE_AIKAR_FLAGS", Value: "true"}, {Name: "JVM_OPTS", Value: "-XX:+UseZGC"}, {Name: "TZ", Value: "UTC"}}
	})
	pod := buildPod(legacy, Config{})
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: MinecraftContainer, Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(time.Now().Add(-time.Hour))}}}}
	// Settings saved while it runs, with more memory: the flags moved into
	// their own fields, out of its environment.
	mc := legacy.DeepCopy()
	mc.Spec.JVM = avsysv1.JVMSpec{AikarFlags: &on, ExtraFlags: "-XX:+UseZGC"}
	mc.Spec.Env = []corev1.EnvVar{{Name: "TZ", Value: "UTC"}}
	mc.Spec.Resources.Memory = resource.MustParse("6Gi")

	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(mc.DeepCopy(), pod).Build()
	r := &Reconciler{Client: cl, Reader: cl, Scheme: scheme}
	if _, pending, _, _, err := r.ensurePod(context.Background(), mc); err != nil || !pending {
		t.Fatalf("saved Settings: pending %v (%v), want pending", pending, err)
	}
	started, ok := StartedWith(pod)
	if !ok {
		t.Fatal("no settings noted")
	}
	back, names := Discard(started, mc, Config{})
	if want := "env,jvm,resources"; strings.Join(sorted(names), ",") != want {
		t.Errorf("put back %v, want %s", names, want)
	}
	if !equality.Semantic.DeepEqual(back, legacy.Spec) {
		t.Errorf("put back as\n%+v\nwant as it started\n%+v", back, legacy.Spec)
	}
	// Saved so, nothing waits.
	after := mc.DeepCopy()
	after.Spec = back
	cl = fake.NewClientBuilder().WithScheme(scheme).WithObjects(after.DeepCopy(), pod).Build()
	r = &Reconciler{Client: cl, Reader: cl, Scheme: scheme}
	if _, pending, _, _, err := r.ensurePod(context.Background(), after); err != nil || pending {
		t.Errorf("after the discard: pending %v (%v), want nothing pending", pending, err)
	}
}

func sorted(s []string) []string {
	s = slices.Clone(s)
	slices.Sort(s)
	return s
}

// Accounts noted for players a server's lists name already, as the panel
// fills them in for servers made before it noted them, ask no restart of a
// running game, and make no stopped or sleeping server's pod again.
func TestFilledAccountsAreNotPending(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := avsysv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	ready := corev1.ContainerStatus{Name: MinecraftContainer, Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(time.Now().Add(-time.Hour))}}}
	cfg := Config{WorkspaceImage: "workspace:1.0.0"}
	lists := func(mc *avsysv1.MinecraftServer) {
		mc.Spec.Ops = []string{"SkyLegoMan"}
		mc.Spec.Whitelist = []string{"SkyLegoMan", "Alex"}
	}
	for _, c := range []struct {
		name  string
		state func(*avsysv1.MinecraftServer)
	}{
		{"running", func(*avsysv1.MinecraftServer) {}},
		{"stopped", func(mc *avsysv1.MinecraftServer) { mc.Spec.State = avsysv1.StateStopped }},
		{"asleep", func(mc *avsysv1.MinecraftServer) {
			mc.Annotations = map[string]string{avsysv1.AnnotationAsleep: "true"}
		}},
	} {
		pod := buildPod(server(func(mc *avsysv1.MinecraftServer) { lists(mc); c.state(mc) }), cfg)
		if WantsMinecraft(server(c.state)) {
			pod.Status.ContainerStatuses = []corev1.ContainerStatus{ready}
		}
		mc := server(func(mc *avsysv1.MinecraftServer) {
			lists(mc)
			c.state(mc)
			mc.Spec.PlayerUUIDs = map[string]string{"skylegoman": "0be3bd65-7518-4cbb-bad3-2b571163c6e2"}
		})
		cl := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&avsysv1.MinecraftServer{}).WithObjects(mc, pod).Build()
		r := &Reconciler{Client: cl, Reader: cl, Scheme: scheme, Config: cfg}
		got, pending, _, _, err := r.ensurePod(context.Background(), mc)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !got.DeletionTimestamp.IsZero() || pending {
			t.Errorf("%s: pod replaced %v, restart pending %v", c.name, !got.DeletionTimestamp.IsZero(), pending)
		}
	}
}
