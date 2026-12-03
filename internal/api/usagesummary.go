package api

import (
	"context"
	"maps"
	"net/http"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/controller"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// The bars at the foot of every page say how much of the cluster is taken:
// what the nodes really use of memory, CPU and disk, whoever uses it. What
// avSYS takes of it (memory given to servers that run, servers' storage and
// snapshots) is said beside, for pointing at the bars. They are the
// same for everyone signed in, and say nothing of whose servers take it.
// They are worked out once for each sample of what nodes use (every
// usageEvery), the first time anyone asks after it, and that answer is
// given to everyone until the next sample.

// usageSummary is the cluster's use, in all.
type usageSummary struct {
	// Available is false where the cluster does not say what its nodes
	// use: nothing else is said.
	Available bool            `json:"available"`
	Memory    *summaryMemory  `json:"memory,omitempty"`
	CPU       *summaryCPU     `json:"cpu,omitempty"`
	Storage   *summaryStorage `json:"storage,omitempty"`
}

type summaryMemory struct {
	// Given is the memory servers that run may use, in bytes; Used what
	// the nodes are using; Total what the nodes have for pods. Servers is
	// what servers' pods are using of Used, where every server that runs
	// was measured.
	Given   int64  `json:"given"`
	Used    int64  `json:"used"`
	Total   int64  `json:"total"`
	Servers *int64 `json:"servers,omitempty"`
}

type summaryCPU struct {
	// In thousandths of a core: in use on the nodes, and what they have
	// for pods; Servers as for memory.
	Used    int64  `json:"used"`
	Total   int64  `json:"total"`
	Servers *int64 `json:"servers,omitempty"`
}

type summaryStorage struct {
	// Used is Servers and Snapshots together, in bytes: the storage given
	// to every server, running or not, and what the organizations'
	// snapshots take.
	Used      int64 `json:"used"`
	Servers   int64 `json:"servers"`
	Snapshots int64 `json:"snapshots"`
	// Disk is what the nodes' disks hold, of everything on them, and Total
	// how large they are: both only where every node that is up says.
	Disk  *int64 `json:"disk,omitempty"`
	Total int64  `json:"total,omitempty"`
}

// summaryCache is the last answer, and the noting of what nodes use it
// was worked out for.
type summaryCache struct {
	// mu is held while one is worked out, so that those asking at once
	// wait for it rather than each working it out.
	mu sync.Mutex
	// noted is the noting of what nodes use it was worked out for: see
	// usage.nodesNoted.
	noted uint64
	view  usageSummary
	// snapshots is measured apart: see snapshotBytes.
	snapshots snapshotSizes
}

// getUsageSummary answers how much of the cluster is taken, to anyone
// signed in.
func (s *Server) getUsageSummary(w http.ResponseWriter, r *http.Request, u *store.User) error {
	writeJSON(w, http.StatusOK, s.usageSummary(r.Context()))
	return nil
}

func (s *Server) usageSummary(ctx context.Context) usageSummary {
	// What the panel last heard is not what is taken now.
	if _, lost := s.reach.lostSince(); lost {
		return usageSummary{}
	}
	available, _ := s.usage.state()
	if !available {
		return usageSummary{}
	}
	s.summary.mu.Lock()
	defer s.summary.mu.Unlock()
	// Worked out again each time what nodes use is noted, or no longer
	// known, whatever else the metrics API says.
	noted := s.usage.nodesNoted()
	if noted == s.summary.noted {
		return s.summary.view
	}
	view, ok := s.workOutSummary(ctx)
	if !ok {
		// Asked again next time rather than kept.
		return view
	}
	s.summary.noted, s.summary.view = noted, view
	return view
}

// workOutSummary works the summary out from what the nodes last said they
// use, the nodes and servers as they are, and the snapshots' sizes. ok is
// false where something could not be read, for it not to be kept.
func (s *Server) workOutSummary(ctx context.Context) (view usageSummary, ok bool) {
	var nodes corev1.NodeList
	if err := s.nodeReader().List(ctx, &nodes); err != nil {
		s.Log.Warn("could not list nodes for the usage bars", "error", err)
		return usageSummary{}, false
	}
	var servers avsysv1.MinecraftServerList
	if err := s.Client.List(ctx, &servers); err != nil {
		s.Log.Warn("could not list servers for the usage bars", "error", err)
		return usageSummary{}, false
	}
	if len(nodes.Items) == 0 {
		return usageSummary{}, true
	}
	memory, cpu := &summaryMemory{}, &summaryCPU{}
	storage := &summaryStorage{}
	var disk int64
	disks := true
	for i := range nodes.Items {
		n := &nodes.Items[i]
		// A node that is down runs nothing and can take nothing: it is left
		// out, rather than hiding the bars until it is back.
		if nodeDown(n) {
			continue
		}
		// Only where every node that is up says what it is using: a part
		// would read as the whole.
		used, known := s.usage.node(n.Name)
		if !known {
			return usageSummary{}, true
		}
		memory.Used += used.Memory
		cpu.Used += used.CPU
		memory.Total += n.Status.Allocatable.Memory().Value()
		cpu.Total += n.Status.Allocatable.Cpu().MilliValue()
		// Disks as for what nodes use, but not knowing them hides only
		// the Storage bar.
		if d, known := s.usage.disk(n.Name); known {
			disk += d.Used
			storage.Total += d.Capacity
		} else {
			disks = false
		}
	}
	if disks {
		storage.Disk = &disk
	} else {
		storage.Total = 0
	}
	for i := range servers.Items {
		mc := &servers.Items[i]
		if controller.HoldsMemory(mc) {
			memory.Given += mc.Spec.Resources.Memory.Value()
		}
		storage.Servers += mc.Spec.Storage.Size.Value()
	}
	if served, known := s.usage.serversInUse(); known {
		memory.Servers, cpu.Servers = &served.Memory, &served.CPU
	}
	storage.Snapshots = s.snapshotBytes(ctx)
	storage.Used = storage.Servers + storage.Snapshots
	return usageSummary{Available: true, Memory: memory, CPU: cpu, Storage: storage}, true
}

// snapshotWait is how long the bars wait for snapshots to be measured.
// Measuring waits for any work on a repository that has it to itself, as
// pruning, which can take minutes: past this, the last measure is said, and
// the next answer has the new one.
var snapshotWait = 2 * time.Second

// snapshotSizes is what each organization's snapshots last took on disk,
// and the measuring under way, if any.
type snapshotSizes struct {
	mu    sync.Mutex
	bytes map[string]int64
	// measuring is closed when the measuring under way ends: nil when none is.
	measuring chan struct{}
}

// snapshotBytes is what every organization's snapshots take on disk, as
// far as can be told: an organization whose repository cannot be measured
// counts as it last did.
func (s *Server) snapshotBytes(ctx context.Context) int64 {
	if s.Backups == nil || !s.Backups.Available() {
		return 0
	}
	sizes := &s.summary.snapshots
	sizes.mu.Lock()
	done := sizes.measuring
	if done == nil {
		done = make(chan struct{})
		sizes.measuring = done
		go func() {
			defer close(done)
			measured := s.measureSnapshots(context.WithoutCancel(ctx))
			sizes.mu.Lock()
			defer sizes.mu.Unlock()
			sizes.bytes, sizes.measuring = measured, nil
		}()
	}
	sizes.mu.Unlock()
	select {
	case <-done:
	case <-time.After(snapshotWait):
	case <-ctx.Done():
	}
	sizes.mu.Lock()
	defer sizes.mu.Unlock()
	var total int64
	for _, b := range sizes.bytes {
		total += b
	}
	return total
}

// measureSnapshots measures every organization's repository, keeping the
// last measure of one that cannot be measured now.
func (s *Server) measureSnapshots(ctx context.Context) map[string]int64 {
	s.summary.snapshots.mu.Lock()
	out := maps.Clone(s.summary.snapshots.bytes)
	s.summary.snapshots.mu.Unlock()
	if out == nil {
		out = map[string]int64{}
	}
	// Every organization: as the panel's administrator is shown them.
	orgs, err := s.Store.OrgsForUser(ctx, &store.User{IsAdmin: true})
	if err != nil {
		return out
	}
	now := map[string]int64{}
	for _, o := range orgs {
		used, err := s.Backups.Usage(ctx, o.Slug)
		if err != nil {
			now[o.Slug] = out[o.Slug]
			continue
		}
		now[o.Slug] = used.Bytes
	}
	// An organization deleted meanwhile is no longer counted.
	return now
}

// nodeDown says whether a node says it is not ready, as one that is off or
// cannot be reached does. A node that says nothing about it is not taken
// for down.
func nodeDown(n *corev1.Node) bool {
	for _, c := range n.Status.Conditions {
		if c.Type == corev1.NodeReady {
			return c.Status != corev1.ConditionTrue
		}
	}
	return false
}
