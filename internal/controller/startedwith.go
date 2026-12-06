package controller

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
)

// annotationStartedWith is on a server's pod: the server's settings as the
// pod was made with them, JSON, gzipped, base64. What waits for a restart
// is what differs between the pod made from these and the pod made from
// the settings now, both as this panel makes pods: what a newer panel
// makes differently is no change of the server's (see ensurePod).
const annotationStartedWith = "avsys.dev/started-with"

// maxStartedWith is as much as the note may take of the pod's annotations,
// which may take 256KiB in all. Settings that would take more are not
// noted: nothing is then said to wait for a restart.
const maxStartedWith = 128 << 10

func encodeStartedWith(spec *avsysv1.MinecraftServerSpec) string {
	raw, err := json.Marshal(spec)
	if err != nil {
		return ""
	}
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	_, _ = zw.Write(raw)
	if zw.Close() != nil {
		return ""
	}
	s := base64.StdEncoding.EncodeToString(b.Bytes())
	if len(s) > maxStartedWith {
		return ""
	}
	return s
}

// NoteStartedWith notes on a pod that it is made with these settings, as
// the controller does as it makes one.
func NoteStartedWith(pod *corev1.Pod, spec *avsysv1.MinecraftServerSpec) {
	if pod.Annotations == nil {
		pod.Annotations = map[string]string{}
	}
	if was := encodeStartedWith(spec); was != "" {
		pod.Annotations[annotationStartedWith] = was
	} else {
		delete(pod.Annotations, annotationStartedWith)
	}
}

// StartedWith is the settings a server's pod was made with, as noted on
// it. False for a pod made before the panel noted them, or whose note
// cannot be read.
func StartedWith(pod *corev1.Pod) (*avsysv1.MinecraftServerSpec, bool) {
	s := pod.Annotations[annotationStartedWith]
	if s == "" {
		return nil, false
	}
	gz, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, false
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(zr, 16<<20))
	if err != nil {
		return nil, false
	}
	spec := &avsysv1.MinecraftServerSpec{}
	if err := json.Unmarshal(raw, spec); err != nil {
		return nil, false
	}
	return spec, true
}

// startedAs is the server as its pod was made: the settings noted on the
// pod, and the rest as it is now. Whether it is to run, its annotations and
// where its ports are reached are no settings a restart is waited for.
func startedAs(pod *corev1.Pod, mc *avsysv1.MinecraftServer) (*avsysv1.MinecraftServer, bool) {
	spec, ok := StartedWith(pod)
	if !ok {
		return nil, false
	}
	was := mc.DeepCopy()
	was.Spec = *spec
	appliedLive(&was.Spec, &mc.Spec)
	return was, true
}

// appliedLive takes into settings a server's game started with what of its
// settings now the game has already: whether it is to run, and its
// operators and whitelist, which the panel gives a running game as they
// change. None of them waits for a restart.
func appliedLive(was, now *avsysv1.MinecraftServerSpec) {
	was.State = now.State
	was.Ops = slices.Clone(now.Ops)
	was.Whitelist = slices.Clone(now.Whitelist)
	was.PlayerUUIDs = maps.Clone(now.PlayerUUIDs)
}

// podHash is the hash of the pod this panel makes for a server.
func podHash(mc *avsysv1.MinecraftServer, cfg Config) string {
	return buildPod(mc, cfg).Annotations[annotationSpecHash]
}

// Discard is a server's settings with what waits for a restart put back as
// its game was started with it, as far as it can be, and the names of the
// settings put back, as in the spec's JSON. was is what its pod notes it
// was made with (see StartedWith).
//
// Only what the game would start differently with is put back: a change
// that needs no restart, or that the game was given as it was made, as its
// operators and whitelist, stays. Nor is all of that: its content, whose
// files may be gone or replaced already, and with content changed, its
// software, which content is pinned to, and its extra ports, opened for
// content, stay waiting for the restart. So does a resource pack
// uploaded, or replaced by another, since.
func Discard(was *avsysv1.MinecraftServerSpec, mc *avsysv1.MinecraftServer, cfg Config) (avsysv1.MinecraftServerSpec, []string) {
	was = was.DeepCopy()
	appliedLive(was, &mc.Spec)
	// "Latest" set by the panel to the version the game runs is no
	// change made to it.
	if mc.Spec.Modpack == nil && was.Version == "LATEST" && mc.Spec.Version != "LATEST" && RanVersion(mc.Status.Version) == mc.Spec.Version {
		was.Version, was.GameJava = mc.Spec.Version, mc.Spec.GameJava
	}
	now := podHash(mc, cfg)
	back := *mc.Spec.DeepCopy()
	contentSame := equality.Semantic.DeepEqual(was.Mods, mc.Spec.Mods) && equality.Semantic.DeepEqual(was.Modpack, mc.Spec.Modpack) && was.DependenciesListed == mc.Spec.DependenciesListed
	from, to := reflect.ValueOf(was).Elem(), reflect.ValueOf(&back).Elem()
	var names []string
	pendingGroups := map[string]bool{}
	for i := range to.NumField() {
		name := specName(to.Type().Field(i))
		if equality.Semantic.DeepEqual(from.Field(i).Interface(), to.Field(i).Interface()) {
			continue
		}
		switch name {
		case "state", "worldOrigin", "mods", "modpack", "dependenciesListed":
			continue
		case "resourcePack":
			if uploadedPack(was.ResourcePack) != uploadedPack(mc.Spec.ResourcePack) {
				continue
			}
		case "ports":
			// Opened for content added since, as for a mod's own port:
			// they go with the content, which stays.
			if !contentSame {
				continue
			}
		}
		// What the game would start with otherwise, this one setting put back.
		alone := mc.DeepCopy()
		reflect.ValueOf(&alone.Spec).Elem().Field(i).Set(from.Field(i))
		if podHash(alone, cfg) == now {
			continue
		}
		if group := fieldGroup[name]; group != "" {
			// Put back together, below: one goes with the others.
			pendingGroups[group] = true
			continue
		}
		to.Field(i).Set(from.Field(i))
		names = append(names, name)
	}
	// Software goes with content, which stays where it changed.
	if !contentSame {
		delete(pendingGroups, "software")
	}
	for i := range to.NumField() {
		if name := specName(to.Type().Field(i)); pendingGroups[fieldGroup[name]] && !equality.Semantic.DeepEqual(from.Field(i).Interface(), to.Field(i).Interface()) {
			to.Field(i).Set(from.Field(i))
			names = append(names, name)
		}
	}
	return back, names
}

// fieldGroup names the settings put back only together, as one: what
// software a server runs (the game version, its loader, and the Java for
// them); and how its game is launched, its JVM flags and its environment,
// where a server made before the flags were settings has them
// (USE_AIKAR_FLAGS, JVM_OPTS), which are not read once the flags are set,
// and which Settings moves into them.
var fieldGroup = map[string]string{
	"version": "software", "loader": "software", "loaderVersion": "software", "gameJava": "software",
	"jvm": "launch", "env": "launch",
}

// specName is a spec field's name in JSON.
func specName(f reflect.StructField) string {
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	if name == "" {
		return f.Name
	}
	return name
}

// uploadedPack says which uploaded resource pack a server has, if any.
func uploadedPack(rp *avsysv1.ResourcePackSpec) string {
	if rp == nil || rp.Uploaded == nil {
		return ""
	}
	return rp.SHA1
}

// discardable is what of a server's settings waiting for a restart Discard
// would put back: nothing, where nothing waits.
func discardable(pod *corev1.Pod, mc *avsysv1.MinecraftServer, pending bool, cfg Config) []string {
	if !pending || pod == nil {
		return nil
	}
	was, ok := StartedWith(pod)
	if !ok {
		return nil
	}
	_, names := Discard(was, mc, cfg)
	return names
}
