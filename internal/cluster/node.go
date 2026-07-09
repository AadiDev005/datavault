// Package cluster wires up a single DataVault node: its Raft instance
// (persistent WAL, snapshots, network transport), the metadata state machine,
// and the local blob store. It also maintains the replicated node registry
// used to locate peers for blob replication.
package cluster

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/hashicorp/raft"
	raftboltdb "github.com/hashicorp/raft-boltdb/v2"

	"github.com/adityatiwari/datavault/internal/blob"
	"github.com/adityatiwari/datavault/internal/fsm"
	"github.com/adityatiwari/datavault/internal/repair"
)

const applyTimeout = 10 * time.Second

// Config describes how to start one node.
type Config struct {
	NodeID         string        // unique, stable id for this node
	RaftAddr       string        // host:port the Raft transport binds/advertises
	HTTPAddr       string        // host:port of this node's HTTP API (blob replication)
	DataDir        string        // where the WAL, snapshots, and blobs live
	Bootstrap      bool          // true ONLY for the first node of a brand-new cluster
	EncryptionKey  []byte        // 32-byte AES key for at-rest encryption, or nil
	RepairInterval time.Duration // how often Replica Repair runs (default 10s)
	StageTTL       time.Duration // staged-blob lease before orphan GC (default 5m)
}

// Node bundles the running Raft instance, its state machine, blob store, and
// the Replica Repair subsystem.
type Node struct {
	Raft *raft.Raft
	FSM  *fsm.Store
	Blob *blob.Store

	repairer  *repair.Repairer
	selfID    string
	selfHTTP  string
	boltStore *raftboltdb.BoltStore
	transport *raft.NetworkTransport
}

// NewNode constructs and starts the Raft node.
func NewNode(cfg Config) (*Node, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o750); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}

	// Local blob store (encrypted at rest if a key is configured).
	blobStore, err := blob.NewStore(filepath.Join(cfg.DataDir, "blobs"), cfg.EncryptionKey)
	if err != nil {
		return nil, fmt.Errorf("blob store: %w", err)
	}

	// State machine. On every committed OpPut it promotes the staged blob (if
	// this node holds it) — the moment durability becomes visibility.
	stateMachine := fsm.New(func(m fsm.FileMeta) {
		if err := blobStore.Commit(m.Hash); err != nil {
			fmt.Fprintf(os.Stderr, "[%s] commit blob %s: %v\n", cfg.NodeID, m.Hash, err)
		}
	})

	rc := raft.DefaultConfig()
	rc.LocalID = raft.ServerID(cfg.NodeID)

	advertise, err := net.ResolveTCPAddr("tcp", cfg.RaftAddr)
	if err != nil {
		return nil, fmt.Errorf("resolve raft addr: %w", err)
	}
	transport, err := raft.NewTCPTransport(cfg.RaftAddr, advertise, 3, 10*time.Second, os.Stderr)
	if err != nil {
		return nil, fmt.Errorf("tcp transport: %w", err)
	}

	// BoltDB serves as BOTH the replicated log store and the stable store
	// (current term, votes): the write-ahead log. Nothing is acknowledged to
	// the leader until it is durably on disk here.
	boltStore, err := raftboltdb.NewBoltStore(filepath.Join(cfg.DataDir, "raft.db"))
	if err != nil {
		return nil, fmt.Errorf("bolt store: %w", err)
	}

	snapshots, err := raft.NewFileSnapshotStore(cfg.DataDir, 2, os.Stderr)
	if err != nil {
		return nil, fmt.Errorf("snapshot store: %w", err)
	}

	r, err := raft.NewRaft(rc, stateMachine, boltStore, boltStore, snapshots, transport)
	if err != nil {
		return nil, fmt.Errorf("new raft: %w", err)
	}

	if cfg.Bootstrap {
		configuration := raft.Configuration{
			Servers: []raft.Server{{ID: rc.LocalID, Address: transport.LocalAddr()}},
		}
		if err := r.BootstrapCluster(configuration).Error(); err != nil {
			return nil, fmt.Errorf("bootstrap: %w", err)
		}
	}

	n := &Node{
		Raft:      r,
		FSM:       stateMachine,
		Blob:      blobStore,
		selfID:    cfg.NodeID,
		selfHTTP:  cfg.HTTPAddr,
		boltStore: boltStore,
		transport: transport,
	}

	// Whenever this node gains leadership, register its own HTTP address in
	// the replicated registry so peers can reach it for blob replication.
	go n.registerSelfOnLeadership()

	// Replica Repair (anti-entropy): each node independently heals its blob
	// set toward RF=all and GCs orphans.
	interval := cfg.RepairInterval
	if interval <= 0 {
		interval = 10 * time.Second
	}
	ttl := cfg.StageTTL
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	n.repairer = repair.New(n, blobStore, interval, ttl)
	n.repairer.Start()

	return n, nil
}

// --- repair.Cluster interface ---

// Files returns live file metadata (implements repair.Cluster).
func (n *Node) Files() []fsm.FileMeta { return n.FSM.List() }

// AllHashesInUse returns hashes referenced by any live file (implements repair.Cluster).
func (n *Node) AllHashesInUse() map[string]bool { return n.FSM.HashesInUse() }

// RepairStats returns the current anti-entropy stats (for /metrics).
func (n *Node) RepairStats() repair.Stats { return n.repairer.Stats() }

// LiveReplicas returns the node IDs that currently hold the blob (this node via
// its authoritative local store, peers via the repairer's periodically-refreshed
// inventory view). This is live replica state, distinct from the immutable
// commit-time replica list recorded in metadata (see DESIGN.md, Option D).
func (n *Node) LiveReplicas(hash string) []string {
	set := map[string]bool{}
	for _, id := range n.repairer.Holders(hash) {
		set[id] = true
	}
	if n.Blob.Has(hash) {
		set[n.selfID] = true
	}
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	return out
}

// LeaderHTTP returns the current leader's HTTP address (via the registry), or "".
func (n *Node) LeaderHTTP() string {
	_, id := n.Raft.LeaderWithID()
	if id == "" {
		return ""
	}
	return n.FSM.Nodes()[string(id)]
}

// TransferLeadership gracefully hands leadership to another node. Must run on
// the current leader. Used by the UI's failover demo to "move the crown"
// without killing a process.
func (n *Node) TransferLeadership() error {
	return n.Raft.LeadershipTransfer().Error()
}

// registerSelfOnLeadership watches for leadership changes and registers this
// node's HTTP address (idempotent) each time it becomes leader.
func (n *Node) registerSelfOnLeadership() {
	for isLeader := range n.Raft.LeaderCh() {
		if !isLeader {
			continue
		}
		for i := 0; i < 5; i++ {
			if err := n.RegisterNode(n.selfID, n.selfHTTP); err == nil {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
}

// RegisterNode records a node's HTTP address in the replicated registry. Must
// run on the leader (it proposes a Raft entry).
func (n *Node) RegisterNode(id, httpAddr string) error {
	cmd := fsm.Command{Op: fsm.OpRegisterNode, NodeID: id, NodeHTTP: httpAddr}
	data, err := json.Marshal(cmd)
	if err != nil {
		return err
	}
	return n.Raft.Apply(data, applyTimeout).Error()
}

// Join adds a follower to the cluster. Must run on the current leader.
func (n *Node) Join(nodeID, raftAddr string) error {
	cfgFuture := n.Raft.GetConfiguration()
	if err := cfgFuture.Error(); err != nil {
		return fmt.Errorf("get configuration: %w", err)
	}
	for _, srv := range cfgFuture.Configuration().Servers {
		if srv.ID == raft.ServerID(nodeID) && srv.Address == raft.ServerAddress(raftAddr) {
			return nil // already a member
		}
	}
	return n.Raft.AddVoter(raft.ServerID(nodeID), raft.ServerAddress(raftAddr), 0, 0).Error()
}

// SelfID returns this node's id.
func (n *Node) SelfID() string { return n.selfID }

// Peers returns the registry minus this node (id -> http address).
func (n *Node) Peers() map[string]string {
	peers := n.FSM.Nodes()
	delete(peers, n.selfID)
	return peers
}

// PeerHTTP returns a peer's HTTP address, if known.
func (n *Node) PeerHTTP(id string) (string, bool) {
	addr, ok := n.FSM.Nodes()[id]
	return addr, ok
}

// WriteQuorum is the number of durable blob replicas required before an
// upload's metadata may be committed: a majority of known nodes (min 1).
func (n *Node) WriteQuorum() int {
	count := len(n.FSM.Nodes())
	if count == 0 {
		return 1
	}
	return count/2 + 1
}

// LeaderAddr returns the raft address of the current leader (or empty).
func (n *Node) LeaderAddr() string {
	addr, _ := n.Raft.LeaderWithID()
	return string(addr)
}

// Close shuts the node down cleanly.
func (n *Node) Close() error {
	if n.repairer != nil {
		n.repairer.Stop()
	}
	if err := n.Raft.Shutdown().Error(); err != nil {
		return err
	}
	return n.boltStore.Close()
}
