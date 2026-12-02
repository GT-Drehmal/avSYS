package controller

import (
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
)

// gameEnv is the game container's environment in the pod made for a server,
// as Kubernetes reads it: where a name is given twice, the last one counts.
func gameEnv(t *testing.T, mc *avsysv1.MinecraftServer) (env map[string]string, jvmOpts int) {
	t.Helper()
	pod := buildPod(mc, Config{})
	env = map[string]string{}
	for _, c := range pod.Spec.Containers {
		if c.Name != MinecraftContainer {
			continue
		}
		for _, e := range c.Env {
			env[e.Name] = e.Value
			if e.Name == "JVM_OPTS" {
				jvmOpts++
			}
		}
		return env, jvmOpts
	}
	t.Fatal("no game in the pod")
	return nil, 0
}

// base64Says is what the JVM makes of the flags on its command line for the
// Base64 intrinsic: the last mention of it counts. "" when none mentions it.
func base64Says(flags string) string {
	said := ""
	for _, f := range strings.Fields(flags) {
		if f == "-XX:-UseBASE64Intrinsics" || f == "-XX:+UseBASE64Intrinsics" {
			said = f
		}
	}
	return said
}

// The game is started with Java's Base64 fast path off on Java 17 and
// newer (CVE-2026-114938). Java 8 does not know the flag and would not
// start, and 8 and 11 are not affected.
func TestBase64Off(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(*avsysv1.MinecraftServer)
		off  bool
	}{
		{"1.16.5, on Java 8", func(mc *avsysv1.MinecraftServer) { mc.Spec.Version = "1.16.5" }, false},
		{"1.16.5 with a mod for Java 11", func(mc *avsysv1.MinecraftServer) {
			mc.Spec.Version = "1.16.5"
			mc.Spec.Mods = []avsysv1.ContentRef{{Project: "newer", Java: 11}}
		}, false},
		{"1.16.5 with a mod for Java 17", func(mc *avsysv1.MinecraftServer) {
			mc.Spec.Version = "1.16.5"
			mc.Spec.Mods = []avsysv1.ContentRef{{Project: "newer", Java: 17}}
		}, true},
		{"1.17.1, on Java 17", func(mc *avsysv1.MinecraftServer) { mc.Spec.Version = "1.17.1" }, true},
		{"1.21.4, on Java 21", nil, true},
		{"26.1, on Java 25", func(mc *avsysv1.MinecraftServer) { mc.Spec.Version = "26.1" }, true},
		{"an unknown version, on the latest", func(mc *avsysv1.MinecraftServer) { mc.Spec.Version = "LATEST" }, true},
		{"a modpack for 1.12.2", func(mc *avsysv1.MinecraftServer) {
			mc.Spec.Modpack = &avsysv1.ModpackSpec{Source: avsysv1.SourceModrinth, Project: "pack", GameVersion: "1.12.2"}
		}, false},
		{"a modpack for 1.20.1", func(mc *avsysv1.MinecraftServer) {
			mc.Spec.Modpack = &avsysv1.ModpackSpec{Source: avsysv1.SourceModrinth, Project: "pack", GameVersion: "1.20.1"}
		}, true},
		// An image of one's own: as far as its name says.
		{"its own image, Java 8", func(mc *avsysv1.MinecraftServer) { mc.Spec.Image = "itzg/minecraft-server:java8" }, false},
		{"its own image, Java 11", func(mc *avsysv1.MinecraftServer) { mc.Spec.Image = "itzg/minecraft-server:java11-jdk" }, false},
		{"its own image, Java 17 on Alpine", func(mc *avsysv1.MinecraftServer) { mc.Spec.Image = "itzg/minecraft-server:java17-alpine" }, true},
		{"its own image, a dated Java 25", func(mc *avsysv1.MinecraftServer) {
			mc.Spec.Image = "ghcr.io/itzg/minecraft-server:2025.10.0-java25"
		}, true},
		{"its own image, the latest", func(mc *avsysv1.MinecraftServer) { mc.Spec.Image = "itzg/minecraft-server:latest" }, true},
		{"its own image, no tag", func(mc *avsysv1.MinecraftServer) { mc.Spec.Image = "localhost:5000/itzg/minecraft-server" }, true},
		{"its own image, by digest", func(mc *avsysv1.MinecraftServer) { mc.Spec.Image = "itzg/minecraft-server@sha256:0123" }, false},
		{"its own image, nothing said", func(mc *avsysv1.MinecraftServer) { mc.Spec.Image = "example.org/minecraft:mine" }, false},
	} {
		env, n := gameEnv(t, server(c.set))
		if got := base64Says(env["JVM_OPTS"]) == base64Off; got != c.off {
			t.Errorf("%s: JVM_OPTS=%q, want it off: %v", c.name, env["JVM_OPTS"], c.off)
		}
		if !c.off && n != 0 {
			t.Errorf("%s: JVM_OPTS set though nothing asked for it: %q", c.name, env["JVM_OPTS"])
		}
	}
}

// A server's own flags are kept before the panel's, which come last so that
// none of the server's turns the fast path on again, and are not given twice.
func TestBase64OffWithOwnFlags(t *testing.T) {
	on := true
	for _, c := range []struct{ own, want string }{
		{"", base64Off},
		{"-XX:+UseZGC\n-Dfoo=bar", "-XX:+UseZGC -Dfoo=bar " + base64Off},
		{"-XX:+UseBASE64Intrinsics", "-XX:+UseBASE64Intrinsics " + base64Off},
		{base64Off, base64Off},
		{base64Off + " -XX:+UseZGC", base64Off + " -XX:+UseZGC"},
		{base64Off + " -XX:+UseBASE64Intrinsics", base64Off + " -XX:+UseBASE64Intrinsics " + base64Off},
	} {
		mc := server(func(mc *avsysv1.MinecraftServer) {
			mc.Spec.JVM = avsysv1.JVMSpec{AikarFlags: &on, ExtraFlags: c.own}
			// An older entry is overridden by the fields, as before.
			mc.Spec.Env = []corev1.EnvVar{{Name: "JVM_OPTS", Value: "-XX:+UseBASE64Intrinsics"}}
		})
		env, n := gameEnv(t, mc)
		if env["JVM_OPTS"] != c.want || n != 1 {
			t.Errorf("own %q: JVM_OPTS=%q (%d of them), want %q once", c.own, env["JVM_OPTS"], n, c.want)
		}
		if base64Says(env["JVM_OPTS"]) != base64Off {
			t.Errorf("own %q: the fast path is on again: %q", c.own, env["JVM_OPTS"])
		}
		if env["USE_AIKAR_FLAGS"] != "true" {
			t.Errorf("own %q: Aikar's flags lost", c.own)
		}
	}

	// A server not using the fields has its flags in its own environment,
	// which would replace the panel's: they are taken in with it, once.
	legacy := []corev1.EnvVar{{Name: "USE_AIKAR_FLAGS", Value: "true"}, {Name: "JVM_OPTS", Value: "-XX:+UseZGC  -XX:+UseBASE64Intrinsics"}, {Name: "TZ", Value: "UTC"}}
	env, n := gameEnv(t, server(func(mc *avsysv1.MinecraftServer) { mc.Spec.Env = legacy }))
	if want := "-XX:+UseZGC -XX:+UseBASE64Intrinsics " + base64Off; env["JVM_OPTS"] != want || n != 1 {
		t.Errorf("own environment: JVM_OPTS=%q (%d of them), want %q once", env["JVM_OPTS"], n, want)
	}
	if env["USE_AIKAR_FLAGS"] != "true" || env["TZ"] != "UTC" {
		t.Error("the rest of the server's own environment was dropped")
	}
	// On Java 8 its own is left as it was.
	env, n = gameEnv(t, server(func(mc *avsysv1.MinecraftServer) { mc.Spec.Version, mc.Spec.Env = "1.16.5", legacy }))
	if env["JVM_OPTS"] != "-XX:+UseZGC  -XX:+UseBASE64Intrinsics" || n != 1 {
		t.Errorf("own environment on Java 8: JVM_OPTS=%q (%d of them)", env["JVM_OPTS"], n)
	}
}

// The flag is the panel's, in the pod it makes: the server's settings are
// not changed for it, so it is no change of the server's own to restart for,
// and it goes into no copy, snapshot or template of them.
func TestBase64OffLeavesSettings(t *testing.T) {
	on := true
	for _, mc := range []*avsysv1.MinecraftServer{
		server(nil),
		server(func(mc *avsysv1.MinecraftServer) {
			mc.Spec.JVM = avsysv1.JVMSpec{AikarFlags: &on, ExtraFlags: "-XX:+UseZGC"}
		}),
		server(func(mc *avsysv1.MinecraftServer) {
			mc.Spec.Env = []corev1.EnvVar{{Name: "JVM_OPTS", Value: "-XX:+UseZGC"}}
		}),
	} {
		before := mc.DeepCopy()
		first := buildPod(mc, Config{})
		if !reflect.DeepEqual(before.Spec, mc.Spec) {
			t.Errorf("making the pod changed the settings: %+v, was %+v", mc.Spec, before.Spec)
		}
		if again := buildPod(mc, Config{}); again.Annotations[annotationSpecHash] != first.Annotations[annotationSpecHash] {
			t.Error("the same settings made a different pod")
		}
	}
}
