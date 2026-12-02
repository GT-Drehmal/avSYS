package controller

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"io"
	"slices"

	corev1 "k8s.io/api/core/v1"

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
}

// podHash is the hash of the pod this panel makes for a server.
func podHash(mc *avsysv1.MinecraftServer, cfg Config) string {
	return buildPod(mc, cfg).Annotations[annotationSpecHash]
}
