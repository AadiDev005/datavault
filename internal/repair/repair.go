// Package repair implements Replica Repair (anti-entropy): the background
// subsystem that drives the cluster toward the replication-factor target and
// cleans up, as specified in DESIGN.md.
//
// It is intentionally leaderless and per-node. Each node independently ensures
// it holds every committed blob; collectively that converges the cluster to
// full replication (RF = all nodes) without any central coordinator. This is
// what lets a node that was down "catch up" on blobs it missed, and what
// backfills the replicas an upload skipped because it only needed a write
// quorum.
package repair

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/adityatiwari/datavault/internal/blob"
	"github.com/adityatiwari/datavault/internal/fsm"
)

// Cluster is the slice of node state the repairer needs. cluster.Node satisfies
// it; kept as an interface so this package doesn't import cluster (no cycle).
type Cluster interface {
	SelfID() string
	Peers() map[string]string // id -> http addr, excluding self
	PeerHTTP(id string) (string, bool)
	Files() []fsm.FileMeta           // live (non-deleted) file metadata
	AllHashesInUse() map[string]bool // hashes referenced by ANY non-deleted file
}

// Stats is a snapshot of repair activity, surfaced via /metrics.
type Stats struct {
	LastRunUnix        int64 `json:"last_run_unix"`
	Runs               int64 `json:"runs"`
	BlobsHealed        int64 `json:"blobs_healed"`
	OrphansCollected   int64 `json:"orphans_collected"`
	UnderReplicatedNow int64 `json:"under_replicated_now"` // committed blobs this node still lacks
	CommittedBlobs     int64 `json:"committed_blobs"`
	StagedBlobs        int64 `json:"staged_blobs"`
}

// Repairer runs the anti-entropy loop for one node.
type Repairer struct {
	cluster  Cluster
	blobs    *blob.Store
	interval time.Duration
	stageTTL time.Duration // staged blobs older than this with no live ref are orphans
	client   *http.Client
	logf     func(string, ...any)

	mu      sync.Mutex
	stats   Stats
	peerInv map[string]map[string]bool // nodeID -> set of committed hashes (live view)
	stop    chan struct{}
}

// New constructs a Repairer.
func New(c Cluster, blobs *blob.Store, interval, stageTTL time.Duration) *Repairer {
	return &Repairer{
		cluster:  c,
		blobs:    blobs,
		interval: interval,
		stageTTL: stageTTL,
		client:   &http.Client{Timeout: 30 * time.Second},
		logf:     func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) },
		peerInv:  make(map[string]map[string]bool),
		stop:     make(chan struct{}),
	}
}

// Start runs the loop until Stop is called.
func (r *Repairer) Start() {
	go func() {
		t := time.NewTicker(r.interval)
		defer t.Stop()
		for {
			select {
			case <-r.stop:
				return
			case <-t.C:
				r.runOnce()
			}
		}
	}()
}

// Stop halts the loop.
func (r *Repairer) Stop() { close(r.stop) }

// Stats returns a copy of the current stats.
func (r *Repairer) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

// Holders returns the peer node IDs whose most recent inventory includes hash.
// This is the "live replica state" (Option D): a periodically refreshed view,
// not a per-read fan-out and not a per-heal consensus write.
func (r *Repairer) Holders(hash string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for id, set := range r.peerInv {
		if set[hash] {
			out = append(out, id)
		}
	}
	return out
}

// pollInventories refreshes the cached view of which committed blobs each peer
// holds. Amortized O(N) per interval — cheap relative to per-read fan-out.
func (r *Repairer) pollInventories() {
	inv := make(map[string]map[string]bool)
	for id, addr := range r.cluster.Peers() {
		resp, err := r.client.Get(fmt.Sprintf("http://%s/internal/inventory", addr))
		if err != nil {
			continue
		}
		var body struct {
			Hashes []string `json:"hashes"`
		}
		if resp.StatusCode == http.StatusOK {
			_ = json.NewDecoder(resp.Body).Decode(&body)
		}
		resp.Body.Close()
		set := make(map[string]bool, len(body.Hashes))
		for _, h := range body.Hashes {
			set[h] = true
		}
		inv[id] = set
	}
	r.mu.Lock()
	r.peerInv = inv
	r.mu.Unlock()
}

// runOnce performs one full anti-entropy pass.
func (r *Repairer) runOnce() {
	healed := r.heal()
	collected := r.gc()
	r.pollInventories()

	committed, _ := r.blobs.ListCommitted()
	staged, _ := r.blobs.ListStaged()

	// Recompute how many committed blobs this node still lacks.
	var missing int64
	for _, m := range r.cluster.Files() {
		if m.Hash != "" && !r.blobs.Has(m.Hash) {
			missing++
		}
	}

	r.mu.Lock()
	r.stats.Runs++
	r.stats.LastRunUnix = nowUnix()
	r.stats.BlobsHealed += healed
	r.stats.OrphansCollected += collected
	r.stats.UnderReplicatedNow = missing
	r.stats.CommittedBlobs = int64(len(committed))
	r.stats.StagedBlobs = int64(len(staged))
	r.mu.Unlock()
}

// heal fetches every committed blob this node is missing from a peer that has
// it, verifying the checksum. Returns the number healed this pass.
func (r *Repairer) heal() int64 {
	var healed int64
	for _, m := range r.cluster.Files() {
		if m.Hash == "" || r.blobs.Has(m.Hash) {
			continue
		}
		// Promote a locally staged copy if we have one; else pull from a peer.
		if r.blobs.HasStaged(m.Hash) {
			if err := r.blobs.Commit(m.Hash); err == nil {
				healed++
				continue
			}
		}
		if r.fetch(m) {
			healed++
		}
	}
	return healed
}

// fetch pulls a blob from any peer that will serve it, staging+verifying then
// committing locally. Tries the recorded replicas first, then all peers.
func (r *Repairer) fetch(m fsm.FileMeta) bool {
	tried := map[string]bool{}
	order := append(append([]string{}, m.Replicas...), keys(r.cluster.Peers())...)
	for _, id := range order {
		if id == r.cluster.SelfID() || tried[id] {
			continue
		}
		tried[id] = true
		addr, ok := r.cluster.PeerHTTP(id)
		if !ok {
			continue
		}
		resp, err := r.client.Get(fmt.Sprintf("http://%s/internal/blobs/%s", addr, m.Hash))
		if err != nil {
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			continue
		}
		_, err = r.blobs.StageVerifying(m.Hash, resp.Body)
		resp.Body.Close()
		if err != nil {
			continue // checksum mismatch or transfer error; try next peer
		}
		if err := r.blobs.Commit(m.Hash); err == nil {
			return true
		}
	}
	return false
}

// gc removes orphaned blobs. Two kinds (both benign "leaked storage", per the
// failure-asymmetry argument in DESIGN.md):
//   - staged blobs past their lease with no live metadata referencing them
//     (abandoned uploads);
//   - committed blobs no live file references anymore (deleted files).
func (r *Repairer) gc() int64 {
	inUse := r.cluster.AllHashesInUse()
	var collected int64

	staged, _ := r.blobs.ListStaged()
	cutoff := time.Now().Add(-r.stageTTL)
	for _, e := range staged {
		if inUse[e.Hash] {
			// referenced by a committed file but not yet promoted — promote it
			_ = r.blobs.Commit(e.Hash)
			continue
		}
		if e.ModTime.Before(cutoff) {
			if err := r.blobs.RemoveStaged(e.Hash); err == nil {
				collected++
			}
		}
	}

	committed, _ := r.blobs.ListCommitted()
	for _, h := range committed {
		if !inUse[h] {
			if err := r.blobs.RemoveCommitted(h); err == nil {
				collected++
			}
		}
	}
	return collected
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func nowUnix() int64 { return time.Now().Unix() }
