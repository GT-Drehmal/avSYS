package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/controller"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// How often each running server's use of memory and CPU is noted, and how
// much of that is kept: six hours, in the panel's memory. A panel that
// restarts starts over.
const (
	usageEvery = 30 * time.Second
	usageKept  = 6 * time.Hour
)

// usageSample is what a server's game was using at one moment. CPU and
// memory are nil where the cluster does not say: players are known all
// the same.
type usageSample struct {
	At time.Time `json:"t"`
	// CPU is in thousandths of a core.
	CPU *int64 `json:"cpu,omitempty"`
	// Memory is in bytes: what the game holds, not counting what the
	// system could take back from it.
	Memory  *int64 `json:"memory,omitempty"`
	Players int32  `json:"players"`
	// TPS is the ticks the game ran a second, and TickTarget those it aims
	// for: nil where the game did not say. MSPT is the milliseconds it
	// took over each tick, where it says.
	TPS        *float64 `json:"tps,omitempty"`
	TickTarget *float64 `json:"tickTarget,omitempty"`
	MSPT       *float64 `json:"mspt,omitempty"`
}

// usage keeps the samples of each server, by namespace/name.
type usage struct {
	mu      sync.Mutex
	samples map[string]*history
	// available is whether the cluster could last be asked, and checked
	// when; a cluster without a metrics API is asked again now and then.
	available bool
	checked   time.Time
	// nodes is what each node was last using in all, by name.
	nodes map[string]nodeInUse
	// disks is what each node's disks last held, by name: of the nodes
	// that answered. disksFailing names those that did not, for saying so
	// only when that changes.
	disks        map[string]nodeDisk
	disksFailing string
	// servers is what every server's pod was last using in all, nil where
	// some server that runs was not measured.
	servers *nodeInUse
	// noted counts the times nodes was set, known or not: what is worked
	// out from it is worked out again when it changes.
	noted uint64
	// nodeSamples is what each node has used in all lately, by name,
	// oldest first, kept as long as servers' samples are.
	nodeSamples map[string][]nodeSample
}

// nodeSample is what a node was using in all at one moment.
type nodeSample struct {
	At time.Time `json:"t"`
	// CPU is in thousandths of a core.
	CPU    int64 `json:"cpu"`
	Memory int64 `json:"memory"`
}

// noteNodes adds what each node is using now to what they have used, and
// lets go of what is older than usageKept, so of a node gone too.
func (u *usage) noteNodes(nodes map[string]nodeInUse, now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.nodeSamples == nil {
		u.nodeSamples = map[string][]nodeSample{}
	}
	for name, n := range nodes {
		u.nodeSamples[name] = append(u.nodeSamples[name], nodeSample{At: now, CPU: n.CPU, Memory: n.Memory})
	}
	for name, samples := range u.nodeSamples {
		cut := 0
		for cut < len(samples) && now.Sub(samples[cut].At) > usageKept {
			cut++
		}
		if cut == len(samples) {
			delete(u.nodeSamples, name)
		} else {
			u.nodeSamples[name] = samples[cut:]
		}
	}
}

// nodeHistory returns a copy of what each node has used lately.
func (u *usage) nodeHistory() map[string][]nodeSample {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := map[string][]nodeSample{}
	for name, samples := range u.nodeSamples {
		out[name] = append([]nodeSample(nil), samples...)
	}
	return out
}

// nodeInUse is what a node is using in all, of everything that runs on it.
type nodeInUse struct {
	// CPU is in thousandths of a core.
	CPU    int64 `json:"cpu"`
	Memory int64 `json:"memory"`
}

func (u *usage) setNodes(nodes map[string]nodeInUse) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.nodes = nodes
	u.noted++
}

// setServers sets what the servers' pods use in all, nil where that is not
// known. Like disks, it is set before what nodes use.
func (u *usage) setServers(servers *nodeInUse) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.servers = servers
}

// serversInUse returns what the servers' pods last used in all, if known.
func (u *usage) serversInUse() (nodeInUse, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.servers == nil {
		return nodeInUse{}, false
	}
	return *u.servers, true
}

// setDisks sets what nodes' disks hold. It is set before what nodes use,
// which is what has the bars worked out again.
func (u *usage) setDisks(disks map[string]nodeDisk) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.disks = disks
}

// disk returns what a node's disks last held, if that is known.
func (u *usage) disk(name string) (nodeDisk, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	d, ok := u.disks[name]
	return d, ok
}

// noteDisksFailing notes which nodes' disks could not be read, and says
// whether that changed.
func (u *usage) noteDisksFailing(names string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	changed := names != u.disksFailing
	u.disksFailing = names
	return changed
}

// nodesNoted is how many times what nodes use has been set, from 1.
func (u *usage) nodesNoted() uint64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.noted
}

// node returns what a node was last using, if that is known.
func (u *usage) node(name string) (nodeInUse, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	n, ok := u.nodes[name]
	return n, ok
}

// history is one server's samples, oldest first. uid is the server's: one
// made under the name of one deleted does not take on its history.
type history struct {
	uid     types.UID
	samples []usageSample
}

func (u *usage) add(key string, uid types.UID, sample usageSample) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.samples == nil {
		u.samples = map[string]*history{}
	}
	h := u.samples[key]
	if h == nil || h.uid != uid {
		h = &history{uid: uid}
		u.samples[key] = h
	}
	h.samples = append(h.samples, sample)
}

// of returns a copy of a server's samples, oldest first.
func (u *usage) of(key string, uid types.UID) []usageSample {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := []usageSample{}
	if h := u.samples[key]; h != nil && h.uid == uid {
		out = append(out, h.samples...)
	}
	return out
}

// keep lets go of the samples of servers that are not in servers, by
// namespace/name and uid, and of any older than usageKept before now,
// also of servers that have not run since.
func (u *usage) keep(servers map[string]types.UID, now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for key, h := range u.samples {
		if uid, ok := servers[key]; !ok || uid != h.uid {
			delete(u.samples, key)
			continue
		}
		cut := 0
		for cut < len(h.samples) && now.Sub(h.samples[cut].At) > usageKept {
			cut++
		}
		if cut == len(h.samples) {
			delete(u.samples, key)
		} else {
			h.samples = h.samples[cut:]
		}
	}
}

func (u *usage) setAvailable(ok bool, at time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.available, u.checked = ok, at
}

func (u *usage) state() (available bool, checked time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.available, u.checked
}

// podMetrics is the part of the metrics API's answer that is read.
type podMetrics struct {
	Items []struct {
		Metadata struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"metadata"`
		Timestamp  time.Time `json:"timestamp"`
		Containers []struct {
			Name  string            `json:"name"`
			Usage map[string]string `json:"usage"`
		} `json:"containers"`
	} `json:"items"`
}

// Metrics is where the panel reads what its pods and the cluster's nodes are
// using: the metrics API's list of each, as the API answers it. Where the
// cluster has no metrics API, the error is the API's own: not found, or
// forbidden. NodeStats is one node's kubelet's summary, which says what its
// disks hold.
type Metrics interface {
	Pods(ctx context.Context) ([]byte, error)
	Nodes(ctx context.Context) ([]byte, error)
	NodeStats(ctx context.Context, node string) ([]byte, error)
}

// kubeMetrics asks the cluster's metrics API.
type kubeMetrics struct{ rest rest.Interface }

func (m kubeMetrics) Pods(ctx context.Context) ([]byte, error) {
	// The panel's own pods only, not every pod in the cluster.
	return m.rest.Get().AbsPath("/apis/metrics.k8s.io/v1beta1/pods").Param("labelSelector", "app.kubernetes.io/managed-by=avsys").Do(ctx).Raw()
}

func (m kubeMetrics) Nodes(ctx context.Context) ([]byte, error) {
	return m.rest.Get().AbsPath("/apis/metrics.k8s.io/v1beta1/nodes").Do(ctx).Raw()
}

func (m kubeMetrics) NodeStats(ctx context.Context, node string) ([]byte, error) {
	return m.rest.Get().AbsPath("/api/v1/nodes", node, "proxy/stats/summary").Do(ctx).Raw()
}

// metrics is where use is read from: nil where nothing can say.
func (s *Server) metrics() Metrics {
	if s.Metrics != nil {
		return s.Metrics
	}
	if s.Kube == nil {
		return nil
	}
	if r := s.Kube.Discovery().RESTClient(); r != nil {
		return kubeMetrics{rest: r}
	}
	return nil
}

// RunUsage notes what each running server's game is using, until ctx ends.
func (s *Server) RunUsage(ctx context.Context) {
	for {
		s.SampleUsage(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-time.After(usageEvery):
		}
	}
}

// SampleUsage notes, as at now, what each running server is using and how
// many are playing on it, and what each node is using in all. RunUsage does
// this every usageEvery; avsys-uitest also does it for the hours before it
// started, so that its pages have something to draw.
func (s *Server) SampleUsage(ctx context.Context, now time.Time) {
	// What the panel last heard is not what servers are doing now: nothing
	// is noted, and the time shows as a gap.
	if _, lost := s.reach.lostSince(); lost {
		s.usage.setNodes(nil)
		s.usage.noteNodes(nil, now)
		return
	}
	var servers avsysv1.MinecraftServerList
	if err := s.Client.List(ctx, &servers); err != nil {
		return
	}
	// The games are asked how fast they tick while the cluster is asked
	// what they use.
	asked := make(chan map[string]tickSample, 1)
	go func() { asked <- s.sampleTicks(ctx, servers.Items) }()
	raw := s.podMetrics(ctx, now)
	ticks := <-asked
	if err := s.noteUsage(raw, ticks, servers.Items, now); err != nil {
		s.Log.Warn("could not read what servers are using", "error", err)
		s.usage.setNodes(nil)
		return
	}
	// What nodes use is shown only as it is now: not known, it is not
	// shown, rather than an old figure.
	if raw == nil {
		s.usage.setNodes(nil)
		s.usage.noteNodes(nil, now)
		return
	}
	s.usage.setAvailable(true, now)
	// Nodes' disks are asked about while the metrics API is.
	disks := make(chan map[string]nodeDisk, 1)
	go func() { disks <- s.nodeDisks(ctx, s.metrics()) }()
	nodes, err := s.nodeMetrics(ctx)
	if err != nil {
		s.Log.Warn("could not read what nodes are using", "error", err)
	}
	s.usage.setDisks(<-disks)
	s.usage.setNodes(nodes)
	s.usage.noteNodes(nodes, now)
}

// podMetrics asks the metrics API what the panel's own pods are using: nil
// where the cluster does not say.
func (s *Server) podMetrics(ctx context.Context, now time.Time) []byte {
	m := s.metrics()
	if m == nil {
		return nil
	}
	// A cluster that had no metrics API is asked again every few minutes,
	// for one installed meanwhile.
	if available, checked := s.usage.state(); !available && !checked.IsZero() && now.Sub(checked) < 5*time.Minute {
		return nil
	}
	raw, err := m.Pods(ctx)
	if err != nil {
		// No metrics API, or none the panel may read: asked again in a few
		// minutes. Anything else is asked again at the next sample, and
		// what is known meanwhile is still shown.
		if apierrors.IsNotFound(err) || apierrors.IsForbidden(err) {
			if available, _ := s.usage.state(); available {
				s.Log.Warn("the cluster no longer says what servers are using", "error", err)
			}
			s.usage.setAvailable(false, now)
		} else {
			s.Log.Warn("could not read what servers are using", "error", err)
		}
		return nil
	}
	return raw
}

// nodeMetrics asks the metrics API what each node is using in all.
func (s *Server) nodeMetrics(ctx context.Context) (map[string]nodeInUse, error) {
	raw, err := s.metrics().Nodes(ctx)
	if err != nil {
		return nil, err
	}
	return nodesInUse(raw)
}

// nodesInUse reads the metrics API's list of nodes.
func nodesInUse(raw []byte) (map[string]nodeInUse, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Usage map[string]string `json:"usage"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	nodes := map[string]nodeInUse{}
	for _, n := range list.Items {
		cpu, memory := quantityOf(n.Usage["cpu"]), quantityOf(n.Usage["memory"])
		nodes[n.Metadata.Name] = nodeInUse{CPU: cpu.MilliValue(), Memory: memory.Value()}
	}
	return nodes, nil
}

// noteUsage notes what each of these servers' games is using, from the
// metrics API's list of pods where there is one, how many players are on
// each that runs, and how fast its game ticks where ticks says, by
// namespace/name. It lets go of what was noted of servers that are gone.
// It also notes what the servers' pods use in all, game and workspace, for
// the usage bars: only where every server that runs was measured.
func (s *Server) noteUsage(raw []byte, ticks map[string]tickSample, servers []avsysv1.MinecraftServer, now time.Time) error {
	type use struct {
		at          time.Time
		cpu, memory int64
	}
	used := map[string]use{}
	// Each server's pod, all its containers.
	whole := map[string]nodeInUse{}
	if raw != nil {
		var list podMetrics
		if err := json.Unmarshal(raw, &list); err != nil {
			return err
		}
		for _, pod := range list.Items {
			if !strings.HasPrefix(pod.Metadata.Namespace, s.Config.NamespacePrefix) {
				continue
			}
			key := pod.Metadata.Namespace + "/" + pod.Metadata.Name
			all := whole[key]
			for _, c := range pod.Containers {
				cpu, memory := quantityOf(c.Usage["cpu"]), quantityOf(c.Usage["memory"])
				all.CPU += cpu.MilliValue()
				all.Memory += memory.Value()
				// The game's own, for its graphs: the workspace beside it is
				// the panel's.
				if c.Name != controller.MinecraftContainer {
					continue
				}
				used[key] = use{at: pod.Timestamp, cpu: cpu.MilliValue(), memory: memory.Value()}
			}
			whole[key] = all
		}
	}
	var servedAll nodeInUse
	servedKnown := raw != nil
	keep := map[string]types.UID{}
	for i := range servers {
		mc := &servers[i]
		key := mc.Namespace + "/" + mc.Name
		keep[key] = mc.UID
		if all, ok := whole[key]; ok {
			servedAll.CPU += all.CPU
			servedAll.Memory += all.Memory
		} else if mc.Status.Phase == avsysv1.PhaseRunning {
			// A part would read as the whole.
			servedKnown = false
		}
		u, measured := used[key]
		if !measured && mc.Status.Phase != avsysv1.PhaseRunning {
			continue
		}
		sample := usageSample{At: now}
		if measured {
			sample.CPU, sample.Memory = &u.cpu, &u.memory
			if !u.at.IsZero() {
				sample.At = u.at
			}
		}
		if p := mc.Status.Players; p != nil {
			sample.Players = p.Online
		}
		if t, ok := ticks[key]; ok {
			sample.TPS, sample.TickTarget, sample.MSPT = &t.TPS, &t.Target, t.MSPT
		}
		s.usage.add(key, mc.UID, sample)
	}
	s.usage.keep(keep, now)
	if servedKnown {
		s.usage.setServers(&servedAll)
	} else {
		s.usage.setServers(nil)
	}
	return nil
}

func quantityOf(s string) resource.Quantity {
	q, err := resource.ParseQuantity(s)
	if err != nil {
		return resource.Quantity{}
	}
	return q
}

// usageView is what a server's page draws its use of memory and CPU from.
type usageView struct {
	// Available is false where the cluster has no metrics API: the
	// samples have players alone.
	Available bool `json:"available"`
	// Limit is the memory the game may use, in bytes.
	Limit int64 `json:"limit"`
	// CPULimit is the CPU the game may use, in thousandths of a core,
	// where that is limited.
	CPULimit int64 `json:"cpuLimit,omitempty"`
	// NoTicks is true where the server's game, asked, did not say how fast
	// it ticks.
	NoTicks bool          `json:"noTicks,omitempty"`
	Every   int           `json:"every"`
	Samples []usageSample `json:"samples"`
}

func (s *Server) getUsage(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, mc, err := s.server(r, u, store.RoleViewer)
	if err != nil {
		return err
	}
	available, _ := s.usage.state()
	view := usageView{
		Available: available,
		Limit:     mc.Spec.Resources.Memory.Value(),
		Every:     int(usageEvery / time.Second),
		Samples:   s.usage.of(a.Namespace+"/"+mc.Name, mc.UID),
		NoTicks:   s.ticks.isSilent(a.Namespace+"/"+mc.Name, mc.UID),
	}
	if cpu := mc.Spec.Resources.CPU; cpu != nil {
		view.CPULimit = cpu.MilliValue()
	}
	writeJSON(w, http.StatusOK, view)
	return nil
}

// nodesUsageView is what the Nodes page draws each node's use from. How
// much each node has is in the list of nodes.
type nodesUsageView struct {
	// Available is false where the cluster has no metrics API.
	Available bool                    `json:"available"`
	Every     int                     `json:"every"`
	Nodes     map[string][]nodeSample `json:"nodes"`
}

// getNodesUsage answers what each node has used lately, for the panel's
// administrator, who alone is shown the Nodes page.
func (s *Server) getNodesUsage(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if !u.IsAdmin {
		return errForbidden
	}
	available, _ := s.usage.state()
	writeJSON(w, http.StatusOK, nodesUsageView{Available: available, Every: int(usageEvery / time.Second), Nodes: s.usage.nodeHistory()})
	return nil
}
