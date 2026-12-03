package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
)

// The usage bars: what the whole cluster's nodes really use of memory, CPU
// and disk, with memory given to servers that run and servers' storage and
// snapshots beside, the same for everyone signed in, with no server or
// organization named. Worked out once per sample of what nodes use, and not
// said at all where the cluster does not say what its nodes use; storage's
// disk alone is left out where a node's kubelet does not say how full it is.
func TestUsageSummary(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()
	gi := int64(1 << 30)

	// Two nodes. Their ephemeral storage is not what is counted: what their
	// kubelets say is.
	addNode := func(name, memory, cores string) {
		t.Helper()
		n := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name}, Status: corev1.NodeStatus{
			Allocatable: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse(memory), corev1.ResourceCPU: resource.MustParse(cores)},
			Capacity:    corev1.ResourceList{corev1.ResourceEphemeralStorage: resource.MustParse("5Ti")},
		}}
		if err := p.srv.Client.Create(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	addNode("pc", "32Gi", "16")
	addNode("pi", "8Gi", "4")
	metrics := &metricsStandIn{
		pods:  `{"items":[]}`,
		nodes: `{"items":[{"metadata":{"name":"pc"},"usage":{"cpu":"2","memory":"6Gi"}},{"metadata":{"name":"pi"},"usage":{"cpu":"100m","memory":"1Gi"}}]}`,
	}
	p.srv.Metrics = metrics
	// pc's 1000 GiB disk holds 300, its images on it too; pi's 200 holds 50.
	metrics.setStats("pc", kubeletStats(300, 1000, 300, 1000))
	metrics.setStats("pi", kubeletStats(50, 200, 0, 0))

	// Snapshots: 100 MiB of alpha's and 200 MiB of beta's.
	dir := t.TempDir()
	restic := filepath.Join(dir, "restic")
	script := `#!/bin/sh
# Slow, and larger, once there is a file named slow beside it.
if [ -f "$(dirname "$0")/slow" ]; then sleep 1; echo '{"total_size": 1073741824, "snapshots_count": 1}'; exit; fi
case "$2" in
  */alpha) echo '{"total_size": 104857600, "snapshots_count": 1}' ;;
  *) echo '{"total_size": 209715200, "snapshots_count": 2}' ;;
esac
`
	if err := os.WriteFile(restic, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	p.srv.Backups.Restic = restic
	for _, org := range []string{"alpha", "beta"} {
		repo := filepath.Join(p.srv.Backups.Dir, org)
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, "config"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Servers: alpha's world runs with 4 GiB and 10 GiB of storage, its
	// idle one is stopped, and beta's runs with 3 GiB, and one is asleep.
	setServer := func(org, name string, state avsysv1.DesiredState, memory, storage string, asleep bool) {
		t.Helper()
		mc := &avsysv1.MinecraftServer{}
		if err := p.srv.Client.Get(ctx, client.ObjectKey{Namespace: p.srv.Namespace(org), Name: name}, mc); err != nil {
			t.Fatal(err)
		}
		mc.Spec.State = state
		mc.Spec.Resources.Memory = resource.MustParse(memory)
		mc.Spec.Storage.Size = resource.MustParse(storage)
		if asleep {
			if mc.Annotations == nil {
				mc.Annotations = map[string]string{}
			}
			mc.Annotations[avsysv1.AnnotationAsleep] = "true"
		}
		if err := p.srv.Client.Update(ctx, mc); err != nil {
			t.Fatal(err)
		}
	}
	setServer("alpha", "world", avsysv1.StateRunning, "4Gi", "10Gi", false)
	p.addServer("alpha", "idle", "idle.alpha.example")
	setServer("alpha", "idle", avsysv1.StateStopped, "6Gi", "5Gi", false)
	p.addServer("beta", "games", "games.beta.example")
	setServer("beta", "games", avsysv1.StateRunning, "3Gi", "20Gi", false)
	p.addServer("beta", "lobby", "lobby.beta.example")
	setServer("beta", "lobby", avsysv1.StateRunning, "2Gi", "1Gi", true)
	// world and games run, and their pods are measured, game and workspace:
	// 3 GiB and 64 MiB, 760 thousandths of a core. A pod of alpha's that is
	// not a server's is not counted.
	running := func(org, name string) {
		t.Helper()
		mc := &avsysv1.MinecraftServer{}
		if err := p.srv.Client.Get(ctx, client.ObjectKey{Namespace: p.srv.Namespace(org), Name: name}, mc); err != nil {
			t.Fatal(err)
		}
		mc.Status.Phase = avsysv1.PhaseRunning
		if err := p.srv.Client.Status().Update(ctx, mc); err != nil {
			t.Fatal(err)
		}
	}
	running("alpha", "world")
	running("beta", "games")
	pod := func(ns, name, cpu, memory string) string {
		return fmt.Sprintf(`{"metadata":{"name":%q,"namespace":%q},"containers":[{"name":"minecraft","usage":{"cpu":%q,"memory":%q}},{"name":"workspace","usage":{"cpu":"5m","memory":"32Mi"}}]}`, name, ns, cpu, memory)
	}
	world, games := pod(p.srv.Namespace("alpha"), "world", "500m", "2Gi"), pod(p.srv.Namespace("beta"), "games", "250m", "1Gi")
	stray := pod(p.srv.Namespace("alpha"), "restore-abc", "1", "1Gi")
	metrics.pods = `{"items":[` + world + "," + games + "," + stray + `]}`

	ask := func(who string) (string, usageSummary) {
		t.Helper()
		rec := p.send(who, "GET", "/usage", nil)
		if rec.Code != 200 {
			t.Fatalf("%s asked for the usage bars: %d %s", who, rec.Code, rec.Body)
		}
		var got usageSummary
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return rec.Body.String(), got
	}

	// Nothing sampled yet: nothing is said, rather than zeros.
	if body, got := ask("viewer"); got.Available || strings.TrimSpace(body) != `{"available":false}` {
		t.Errorf("before any sample: %s", body)
	}
	if code, _ := p.do("", "GET", "/usage", ""); code != 401 {
		t.Errorf("signed out: %d, want 401", code)
	}

	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	p.srv.SampleUsage(ctx, at)
	body, got := ask("root")
	if !got.Available || got.Memory == nil || got.CPU == nil || got.Storage == nil {
		t.Fatalf("after a sample: %s", body)
	}
	if m := *got.Memory; m.Given != 7*gi || m.Used != 7*gi || m.Total != 40*gi {
		t.Errorf("memory %+v; want 7 GiB given of 40, 7 in use", m)
	}
	if c := *got.CPU; c.Used != 2100 || c.Total != 20000 {
		t.Errorf("cpu %+v; want 2100 of 20000", c)
	}
	mib := int64(1 << 20)
	if m := got.Memory; m.Servers == nil || *m.Servers != 3*gi+64*mib {
		t.Errorf("servers' memory %v; want 3 GiB and 64 MiB", m.Servers)
	}
	if c := got.CPU; c.Servers == nil || *c.Servers != 760 {
		t.Errorf("servers' cpu %v; want 760", c.Servers)
	}
	if s := *got.Storage; s.Servers != 36*gi || s.Snapshots != 300*mib || s.Used != 36*gi+300*mib || s.Disk == nil || *s.Disk != 350*gi || s.Total != 1200*gi {
		t.Errorf("storage %+v; want 350 GiB in use of 1200 GiB, of which 36 GiB of servers and 300 MiB of snapshots", s)
	}

	// The same for everyone signed in, whatever organization they are in or
	// not, and naming none of them or their servers.
	for _, who := range []string{"owner", "viewer", "outsider"} {
		if theirs, _ := ask(who); theirs != body {
			t.Errorf("%s was told %s; root %s", who, theirs, body)
		}
	}
	for _, name := range []string{"alpha", "beta", "world", "games", "lobby", "pc", "pi"} {
		if strings.Contains(body, name) {
			t.Errorf("the answer names %q: %s", name, body)
		}
	}

	// A server that runs whose pod the metrics API does not say: the
	// servers' share is not said, rather than a part of it; the rest is.
	metrics.pods = `{"items":[` + world + `]}`
	p.srv.SampleUsage(ctx, at.Add(usageEvery/8))
	if body, got := ask("viewer"); !got.Available || got.Memory.Servers != nil || got.CPU.Servers != nil || strings.Contains(body, `"servers":0`) ||
		got.Memory.Used != 7*gi || got.Storage.Servers != 36*gi {
		t.Errorf("with a running server not measured: %s", body)
	}
	metrics.pods = `{"items":[` + world + "," + games + `]}`
	p.srv.SampleUsage(ctx, at.Add(usageEvery/4))
	if _, got := ask("viewer"); got.Memory.Servers == nil || *got.Memory.Servers != 3*gi+64*mib {
		t.Errorf("measured again: %v", got.Memory.Servers)
	}

	// Kept until the next sample: a server started meanwhile counts from then.
	setServer("alpha", "idle", avsysv1.StateRunning, "6Gi", "5Gi", false)
	if _, again := ask("viewer"); again.Memory.Given != 7*gi {
		t.Errorf("worked out again before the next sample: %d given", again.Memory.Given)
	}
	p.srv.SampleUsage(ctx, at.Add(usageEvery))
	if _, again := ask("viewer"); again.Memory.Given != 13*gi {
		t.Errorf("after the next sample, %d given; want 13 GiB", again.Memory.Given)
	}

	// A node whose kubelet does not say how full its disk is: storage has
	// no disk or total, and the rest is said all the same.
	addNode("nas", "4Gi", "2")
	metrics.nodes = `{"items":[{"metadata":{"name":"pc"},"usage":{"cpu":"2","memory":"6Gi"}},{"metadata":{"name":"pi"},"usage":{"cpu":"100m","memory":"1Gi"}},{"metadata":{"name":"nas"},"usage":{"cpu":"0","memory":"0"}}]}`
	p.srv.SampleUsage(ctx, at.Add(2*usageEvery))
	noDisk := func(why string) {
		t.Helper()
		body, got := ask("viewer")
		if !got.Available || got.Storage == nil || got.Storage.Disk != nil || got.Storage.Total != 0 || strings.Contains(body, `"disk"`) || strings.Contains(body, `"total":0`) ||
			got.Storage.Servers != 36*gi || got.Memory.Total != 44*gi || got.CPU.Total != 22000 {
			t.Errorf("%s: %s", why, body)
		}
	}
	noDisk("with a node of unknown disk")
	// One that does not answer at all: given up on, and the sample does not
	// wait long for it.
	defer func(wait time.Duration) { nodeStatsWait = wait }(nodeStatsWait)
	nodeStatsWait = 100 * time.Millisecond
	metrics.mu.Lock()
	metrics.hang = map[string]bool{"nas": true}
	metrics.mu.Unlock()
	started := time.Now()
	p.srv.SampleUsage(ctx, at.Add(2*usageEvery+usageEvery/2))
	if took := time.Since(started); took > 2*time.Second {
		t.Errorf("a sample waited %v for a kubelet that does not answer", took)
	}
	noDisk("with a kubelet that does not answer")
	metrics.mu.Lock()
	metrics.hang = nil
	metrics.mu.Unlock()
	// It says what it holds: counted.
	metrics.setStats("nas", kubeletStats(10, 100, 0, 0))
	p.srv.SampleUsage(ctx, at.Add(2*usageEvery+3*usageEvery/4))
	if body, got := ask("viewer"); got.Storage == nil || got.Storage.Disk == nil || *got.Storage.Disk != 360*gi || got.Storage.Total != 1300*gi {
		t.Errorf("with every kubelet answering: %s", body)
	}

	// One node the metrics API does not answer for: nothing, rather than part.
	metrics.nodes = `{"items":[{"metadata":{"name":"pc"},"usage":{"cpu":"2","memory":"6Gi"}}]}`
	p.srv.SampleUsage(ctx, at.Add(3*usageEvery))
	if body, got := ask("viewer"); got.Available {
		t.Errorf("with a node not measured: %s", body)
	}

	// A node that is down, and so not measured: left out, and the bars stay.
	down := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "pi5"}, Status: corev1.NodeStatus{
		Allocatable: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("8Gi"), corev1.ResourceCPU: resource.MustParse("4")},
		Capacity:    corev1.ResourceList{corev1.ResourceEphemeralStorage: resource.MustParse("100Gi")},
		Conditions:  []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionUnknown}},
	}}
	if err := p.srv.Client.Create(ctx, down); err != nil {
		t.Fatal(err)
	}
	metrics.nodes = `{"items":[{"metadata":{"name":"pc"},"usage":{"cpu":"2","memory":"6Gi"}},{"metadata":{"name":"pi"},"usage":{"cpu":"100m","memory":"1Gi"}},{"metadata":{"name":"nas"},"usage":{"cpu":"0","memory":"0"}}]}`
	p.srv.SampleUsage(ctx, at.Add(3*usageEvery+usageEvery/4))
	if body, got := ask("viewer"); !got.Available || got.Memory.Total != 44*gi || got.CPU.Total != 22000 ||
		got.Storage.Disk == nil || *got.Storage.Disk != 360*gi || got.Storage.Total != 1300*gi {
		t.Errorf("with a node that is down: %s", body)
	}
	metrics.mu.Lock()
	asked := metrics.asked["pi5"]
	metrics.mu.Unlock()
	if asked != 0 {
		t.Errorf("the kubelet of a node that is down was asked %d times", asked)
	}

	// The metrics API fails for a while, but not as one that is not there:
	// what nodes used is no longer known, and nothing is said.
	metrics.err = errors.New("the metrics API timed out")
	p.srv.SampleUsage(ctx, at.Add(3*usageEvery+usageEvery/2))
	if body, got := ask("viewer"); got.Available {
		t.Errorf("with the metrics API failing: %s", body)
	}
	metrics.err = nil

	// The cluster can no longer be reached: nothing.
	metrics.nodes = `{"items":[{"metadata":{"name":"pc"},"usage":{"cpu":"2","memory":"6Gi"}},{"metadata":{"name":"pi"},"usage":{"cpu":"100m","memory":"1Gi"}},{"metadata":{"name":"nas"},"usage":{"cpu":"0","memory":"0"}}]}`
	p.srv.SampleUsage(ctx, at.Add(4*usageEvery))
	if _, got := ask("viewer"); !got.Available {
		t.Fatal("not available again")
	}
	p.srv.reach.mu.Lock()
	p.srv.reach.lost = true
	p.srv.reach.mu.Unlock()
	if body, got := ask("viewer"); got.Available {
		t.Errorf("with the cluster out of reach: %s", body)
	}
	p.srv.reach.mu.Lock()
	p.srv.reach.lost = false
	p.srv.reach.mu.Unlock()

	// Snapshots that take long to measure, as while a repository is pruned:
	// the last measure is said rather than waited for, and kept until the
	// measuring is done.
	defer func(wait time.Duration) { snapshotWait = wait }(snapshotWait)
	snapshotWait = 50 * time.Millisecond
	if err := os.WriteFile(filepath.Join(dir, "slow"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p.srv.SampleUsage(ctx, at.Add(5*usageEvery))
	started = time.Now()
	if _, got := ask("viewer"); got.Storage.Snapshots != 300*mib || time.Since(started) > 900*time.Millisecond {
		t.Errorf("while measuring took long: %d bytes of snapshots after %v; want the last measure at once", got.Storage.Snapshots, time.Since(started))
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		p.srv.summary.snapshots.mu.Lock()
		measuring := p.srv.summary.snapshots.measuring
		p.srv.summary.snapshots.mu.Unlock()
		if measuring == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("still measuring snapshots after 10s")
		}
		time.Sleep(20 * time.Millisecond)
	}
	p.srv.summary.snapshots.mu.Lock()
	kept := p.srv.summary.snapshots.bytes["alpha"] + p.srv.summary.snapshots.bytes["beta"]
	p.srv.summary.snapshots.mu.Unlock()
	if kept != 2<<30 {
		t.Errorf("after the slow measure, %d bytes kept; want 2 GiB", kept)
	}
	if err := os.Remove(filepath.Join(dir, "slow")); err != nil {
		t.Fatal(err)
	}

	// The metrics API goes away: nothing.
	metrics.err = apierrors.NewNotFound(schema.GroupResource{Group: "metrics.k8s.io", Resource: "pods"}, "")
	p.srv.SampleUsage(ctx, at.Add(6*usageEvery))
	if body, got := ask("viewer"); got.Available || strings.TrimSpace(body) != `{"available":false}` {
		t.Errorf("without a metrics API: %s", body)
	}
}

// kubeletStats is a kubelet's summary of a node whose disk holds used of
// capacity GiB, with its images on a disk of their own holding imgUsed of
// imgCapacity, or on the same disk where imgCapacity is 0.
func kubeletStats(used, capacity, imgUsed, imgCapacity int64) string {
	gi := int64(1 << 30)
	fs := func(used, capacity, images int64) string {
		return fmt.Sprintf(`{"time":"2026-11-01T12:00:00Z","availableBytes":%d,"capacityBytes":%d,"usedBytes":%d,"inodesFree":1,"inodes":2,"inodesUsed":1}`, (capacity-used)*gi, capacity*gi, images*gi)
	}
	img := fs(used, capacity, 6)
	if imgCapacity > 0 {
		img = fs(imgUsed, imgCapacity, 6)
	}
	return fmt.Sprintf(`{"node":{"nodeName":"n","fs":%s,"runtime":{"imageFs":%s,"containerFs":%s}},"pods":[{"podRef":{"name":"p"}}]}`,
		fs(used, capacity, used), img, img)
}

// A kubelet's summary: the disk pods' files are on, and the images' where
// that is a disk of its own, counting what is not left there.
func TestDiskOf(t *testing.T) {
	gi := int64(1 << 30)
	for _, c := range []struct {
		name, raw   string
		used, total int64
		ok          bool
	}{
		{"images on the same disk", kubeletStats(300, 1000, 0, 0), 300 * gi, 1000 * gi, true},
		{"images on a disk of their own", kubeletStats(300, 1000, 40, 100), 340 * gi, 1100 * gi, true},
		// Measured a moment apart, as the kubelet does: the same disk.
		{"images on the same disk, with room left measured apart", kubeletStats(300, 1000, 301, 1000), 300 * gi, 1000 * gi, true},
		{"no disk said", `{"node":{"nodeName":"n"}}`, 0, 0, false},
		{"no runtime said", `{"node":{"fs":{"capacityBytes":100,"usedBytes":10}}}`, 10, 100, true},
		{"not a summary", `<html>`, 0, 0, false},
	} {
		got, ok := diskOf([]byte(c.raw))
		if ok != c.ok || got.Used != c.used || got.Capacity != c.total {
			t.Errorf("%s: %+v %v; want %d of %d, %v", c.name, got, ok, c.used, c.total, c.ok)
		}
	}
}
