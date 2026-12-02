package api

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
)

// What each node's disk holds, for the Storage bar. The metrics API does not
// say: each node's kubelet is asked for its summary, through the API
// server's proxy to it (nodes/proxy, get only), once per usage sample.
//
// The disk counted is the one the kubelet keeps pods' files on (its "node
// filesystem", that of /var/lib/kubelet), and the one container images are
// kept on where that is a disk of another size. Volumes on another disk still,
// as a local-path provisioner can be set to, are not counted.

// nodeStatsWait is how long one node's kubelet is waited for: the nodes are
// asked at once, so a sample waits no longer than this for all of them.
var nodeStatsWait = 3 * time.Second

var errNoDisk = errors.New("the kubelet does not say how full its disk is")

// nodeDisk is what a node's disks hold, in bytes.
type nodeDisk struct {
	Used     int64
	Capacity int64
}

// kubeletSummary is the part of a kubelet's summary that is read.
type kubeletSummary struct {
	Node struct {
		Fs      *kubeletFs `json:"fs"`
		Runtime *struct {
			ImageFs *kubeletFs `json:"imageFs"`
		} `json:"runtime"`
	} `json:"node"`
}

type kubeletFs struct {
	AvailableBytes *int64 `json:"availableBytes"`
	CapacityBytes  *int64 `json:"capacityBytes"`
	UsedBytes      *int64 `json:"usedBytes"`
}

// diskOf reads a kubelet's summary: false where it does not say how large
// the node's disk is and what it holds.
func diskOf(raw []byte) (nodeDisk, bool) {
	var sum kubeletSummary
	if err := json.Unmarshal(raw, &sum); err != nil {
		return nodeDisk{}, false
	}
	fs := sum.Node.Fs
	if fs == nil || fs.CapacityBytes == nil || fs.UsedBytes == nil || *fs.CapacityBytes <= 0 {
		return nodeDisk{}, false
	}
	disk := nodeDisk{Used: *fs.UsedBytes, Capacity: *fs.CapacityBytes}
	// Images on a disk of their own: counted too. The kubelet measures the
	// two apart, so the room left on one disk can differ between them: a
	// disk of another size is taken for another disk, and one of the same
	// size for the same, never counted twice. Its usedBytes is what the
	// images take, not the disk: what is not left is counted.
	if rt := sum.Node.Runtime; rt != nil && rt.ImageFs != nil {
		img := rt.ImageFs
		if img.CapacityBytes != nil && img.AvailableBytes != nil && *img.CapacityBytes > 0 && *img.CapacityBytes != *fs.CapacityBytes {
			disk.Capacity += *img.CapacityBytes
			disk.Used += max(0, *img.CapacityBytes-*img.AvailableBytes)
		}
	}
	return disk, true
}

// nodeDisks asks each node that is up what its disks hold, all at once: a
// node that does not answer in time is left out, and the Storage bar is
// then not shown.
func (s *Server) nodeDisks(ctx context.Context, m Metrics) map[string]nodeDisk {
	var nodes corev1.NodeList
	if err := s.nodeReader().List(ctx, &nodes); err != nil {
		return nil
	}
	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		disks  = map[string]nodeDisk{}
		failed []string
		why    error
	)
	for i := range nodes.Items {
		n := &nodes.Items[i]
		if nodeDown(n) {
			continue
		}
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(ctx, nodeStatsWait)
			defer cancel()
			raw, err := m.NodeStats(ctx, n.Name)
			disk, ok := nodeDisk{}, false
			if err == nil {
				if disk, ok = diskOf(raw); !ok {
					err = errNoDisk
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if !ok {
				failed = append(failed, n.Name)
				if why == nil {
					why = err
				}
				return
			}
			disks[n.Name] = disk
		})
	}
	wg.Wait()
	// Said once when it starts or changes, not every sample.
	slices.Sort(failed)
	if s.usage.noteDisksFailing(strings.Join(failed, ", ")) && len(failed) > 0 {
		// Forbidden: the panel's role is without get on nodes/proxy.
		s.Log.Warn("could not read how full nodes' disks are; the Storage bar is not shown", "nodes", failed, "error", why)
	}
	return disks
}
