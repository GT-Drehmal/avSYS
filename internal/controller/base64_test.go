package controller

import (
	"os"
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
)

// gameEnv is the game container's environment in the pod made for a server.
func gameEnv(t *testing.T, mc *avsysv1.MinecraftServer) []corev1.EnvVar {
	t.Helper()
	for _, c := range buildPod(mc, Config{}).Spec.Containers {
		if c.Name == MinecraftContainer {
			return c.Env
		}
	}
	t.Fatal("no game in the pod")
	return nil
}

// resolved is an environment as Kubernetes gives it to the container: in
// order, each $(NAME) the value of NAME so far (or left as it is when there
// is none), and of a name given twice the last.
func resolved(env []corev1.EnvVar, from map[string]string) map[string]string {
	out := map[string]string{}
	for _, e := range env {
		v := e.Value
		if e.ValueFrom != nil {
			v = from[e.Name]
		}
		out[e.Name] = os.Expand(strings.NewReplacer("$(", "${", ")", "}").Replace(v), func(name string) string {
			if was, ok := out[name]; ok {
				return was
			}
			return "$(" + name + ")"
		})
	}
	return out
}

// launched is the options the java launcher starts the game with, as the
// image puts them together: JDK_JAVA_OPTIONS ahead of Aikar's, the heap
// and JVM_OPTS.
func launched(env map[string]string) []string {
	return append(strings.Fields(env["JDK_JAVA_OPTIONS"]), strings.Fields(env["JVM_OPTS"])...)
}

// base64Says is what the JVM makes of the options it is started with for
// the Base64 intrinsic: the last mention of it counts. "" when none does.
func base64Says(flags []string) string {
	said := ""
	for _, f := range flags {
		if f == "-XX:-UseBASE64Intrinsics" || f == "-XX:+UseBASE64Intrinsics" {
			said = f
		}
	}
	return said
}

// The game is started with Java's Base64 fast path off on Java 17 and
// newer (CVE-2026-114938). Java 8 does not know the flag, and 8 and 11 are
// not affected.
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
		raw := gameEnv(t, server(c.set))
		env := resolved(raw, nil)
		if got := base64Says(launched(env)) == base64Off; got != c.off {
			t.Errorf("%s: JDK_JAVA_OPTIONS=%q, want it off: %v", c.name, env["JDK_JAVA_OPTIONS"], c.off)
		}
		for _, e := range raw {
			if !c.off && e.Name == "JDK_JAVA_OPTIONS" {
				t.Errorf("%s: JDK_JAVA_OPTIONS set though nothing asked for it: %q", c.name, e.Value)
			}
		}
	}
}

// The server's own flags, in its fields or its own environment, are left
// exactly as they were: the panel's flag goes ahead of them, apart.
func TestBase64OffLeavesOwnFlags(t *testing.T) {
	on := true
	for _, own := range []string{"", "-XX:+UseZGC\n-Dfoo=bar", base64Off} {
		mc := server(func(mc *avsysv1.MinecraftServer) {
			mc.Spec.JVM = avsysv1.JVMSpec{AikarFlags: &on, ExtraFlags: own}
		})
		env := resolved(gameEnv(t, mc), nil)
		if want := strings.Join(strings.Fields(own), " "); env["JVM_OPTS"] != want {
			t.Errorf("own %q: JVM_OPTS=%q, want them as they were", own, env["JVM_OPTS"])
		}
		if env["JDK_JAVA_OPTIONS"] != base64Off || base64Says(launched(env)) != base64Off {
			t.Errorf("own %q: JDK_JAVA_OPTIONS=%q", own, env["JDK_JAVA_OPTIONS"])
		}
	}
	// One's own that turns it on again is one's own choice: it comes after.
	mc := server(func(mc *avsysv1.MinecraftServer) { mc.Spec.JVM.ExtraFlags = "-XX:+UseBASE64Intrinsics" })
	if got := base64Says(launched(resolved(gameEnv(t, mc), nil))); got != "-XX:+UseBASE64Intrinsics" {
		t.Errorf("the server's own -XX:+UseBASE64Intrinsics did not count: %q", got)
	}

	// JVM_OPTS in its own environment, made of another variable before it
	// or read from a Secret, stays as it is and where it is.
	fromSecret := &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
		LocalObjectReference: corev1.LocalObjectReference{Name: "flags"}, Key: "jvm",
	}}
	for name, own := range map[string][]corev1.EnvVar{
		"made of another": {{Name: "GC", Value: "-XX:+UseZGC"}, {Name: "JVM_OPTS", Value: "$(GC) -Dfoo=bar"}, {Name: "TZ", Value: "UTC"}},
		"from a Secret":   {{Name: "JVM_OPTS", ValueFrom: fromSecret}},
	} {
		raw := gameEnv(t, server(func(mc *avsysv1.MinecraftServer) { mc.Spec.Env = own }))
		var tail []corev1.EnvVar
		for i, e := range raw {
			if e.Name == own[0].Name {
				tail = raw[i:]
				break
			}
		}
		if !reflect.DeepEqual(tail, own) {
			t.Errorf("%s: the server's own environment is not as it was, last: %+v", name, tail)
		}
		env := resolved(raw, map[string]string{"JVM_OPTS": "-XX:+UseZGC"})
		if env["JDK_JAVA_OPTIONS"] != base64Off || env["JVM_OPTS"] != "-XX:+UseZGC -Dfoo=bar" && env["JVM_OPTS"] != "-XX:+UseZGC" {
			t.Errorf("%s: JDK_JAVA_OPTIONS=%q JVM_OPTS=%q", name, env["JDK_JAVA_OPTIONS"], env["JVM_OPTS"])
		}
	}
}

// A server that sets JDK_JAVA_OPTIONS itself keeps it: the panel's entry
// comes after it and adds the flag to it, as Kubernetes expands it.
func TestBase64OffWithOwnJDKOptions(t *testing.T) {
	fromMap := &corev1.EnvVarSource{ConfigMapKeyRef: &corev1.ConfigMapKeySelector{
		LocalObjectReference: corev1.LocalObjectReference{Name: "java"}, Key: "options",
	}}
	for name, c := range map[string]struct {
		own  corev1.EnvVar
		from map[string]string
		want string
	}{
		"plain":            {corev1.EnvVar{Name: "JDK_JAVA_OPTIONS", Value: "-Dfoo=bar"}, nil, "-Dfoo=bar " + base64Off},
		"from a ConfigMap": {corev1.EnvVar{Name: "JDK_JAVA_OPTIONS", ValueFrom: fromMap}, map[string]string{"JDK_JAVA_OPTIONS": "-Xss1m"}, "-Xss1m " + base64Off},
		"turning it on":    {corev1.EnvVar{Name: "JDK_JAVA_OPTIONS", Value: "-XX:+UseBASE64Intrinsics"}, nil, "-XX:+UseBASE64Intrinsics " + base64Off},
	} {
		raw := gameEnv(t, server(func(mc *avsysv1.MinecraftServer) { mc.Spec.Env = []corev1.EnvVar{c.own} }))
		n := 0
		for _, e := range raw {
			if e.Name == "JDK_JAVA_OPTIONS" {
				n++
			}
		}
		if last := raw[len(raw)-1]; n != 2 || !reflect.DeepEqual(raw[len(raw)-2], c.own) || last.Value != "$(JDK_JAVA_OPTIONS) "+base64Off {
			t.Errorf("%s: want the server's own, then the panel's, got %+v", name, raw)
		}
		if got := resolved(raw, c.from)["JDK_JAVA_OPTIONS"]; got != c.want {
			t.Errorf("%s: JDK_JAVA_OPTIONS=%q, want %q", name, got, c.want)
		}
	}
	// On Java 8 it is left alone.
	raw := gameEnv(t, server(func(mc *avsysv1.MinecraftServer) {
		mc.Spec.Version, mc.Spec.Env = "1.16.5", []corev1.EnvVar{{Name: "JDK_JAVA_OPTIONS", Value: "-Dfoo=bar"}}
	}))
	if last := raw[len(raw)-1]; last.Name != "JDK_JAVA_OPTIONS" || last.Value != "-Dfoo=bar" {
		t.Errorf("Java 8: %+v", raw)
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
			mc.Spec.Env = []corev1.EnvVar{{Name: "JDK_JAVA_OPTIONS", Value: "-Dfoo=bar"}}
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
