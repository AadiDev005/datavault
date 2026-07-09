// Package fsm implements the Raft finite state machine for DataVault.
//
// The FSM holds file *metadata* only — never the file bytes. The actual
// blob (file content) is replicated out of band and identified here by its
// content hash. This is the key architectural decision: putting multi-GB
// blobs through the consensus log would make every AppendEntries, election
// replay, and snapshot enormous. Raft carries small metadata records; blobs
// travel separately.
package fsm

import (
	"encoding/json"
	"fmt"
	"io"
	"sync"

	"github.com/hashicorp/raft"
)

// Operations that can be applied to the state machine.
const (
	OpPut          = "put"
	OpDelete       = "delete"
	OpRegisterNode = "register_node"
)

// FileMeta is the metadata record replicated through the Raft log.
type FileMeta struct {
	Key       string   `json:"key"`
	Hash      string   `json:"hash"`  // SHA-256 of the blob content
	Size      int64    `json:"size"`  // blob size in bytes
	Owner     string   `json:"owner"` // owner identity
	Replicas  []string `json:"replicas"`
	Version   int      `json:"version"`
	UpdatedAt int64    `json:"updated_at"` // unix nanos
	Deleted   bool     `json:"deleted"`    // tombstone (see garbage collection, later phase)
}

// Command is the unit written to the Raft log. It is applied on every node
// in the exact same order, so the metadata state is identical everywhere.
type Command struct {
	Op       string   `json:"op"`
	Meta     FileMeta `json:"meta"`
	Key      string   `json:"key"`
	NodeID   string   `json:"node_id,omitempty"`   // for OpRegisterNode
	NodeHTTP string   `json:"node_http,omitempty"` // for OpRegisterNode
}

// Store is the state machine: a thread-safe map of file metadata (plus the
// node registry) rebuilt deterministically by replaying committed log entries.
type Store struct {
	mu    sync.RWMutex
	files map[string]FileMeta
	nodes map[string]string // node id -> http address (for blob replication)

	// onCommit is invoked after an OpPut is applied, on every node. It is how
	// a node promotes a staged blob to committed at the moment its metadata
	// becomes visible cluster-wide. Kept as a hook so the FSM has no direct
	// dependency on the blob store.
	onCommit func(FileMeta)
}

// New returns an empty state machine. onCommit may be nil.
func New(onCommit func(FileMeta)) *Store {
	if onCommit == nil {
		onCommit = func(FileMeta) {}
	}
	return &Store{
		files:    make(map[string]FileMeta),
		nodes:    make(map[string]string),
		onCommit: onCommit,
	}
}

// Apply is invoked by Raft once a log entry has been committed by a quorum.
// The return value is delivered to whoever called raft.Apply on the leader.
func (s *Store) Apply(l *raft.Log) interface{} {
	var cmd Command
	if err := json.Unmarshal(l.Data, &cmd); err != nil {
		return fmt.Errorf("fsm: unmarshal command: %w", err)
	}

	switch cmd.Op {
	case OpPut:
		s.mu.Lock()
		m := cmd.Meta
		// Versioning comes almost free with an append-only log: each write
		// to an existing key bumps the version.
		if existing, ok := s.files[m.Key]; ok {
			m.Version = existing.Version + 1
		} else {
			m.Version = 1
		}
		m.Deleted = false
		s.files[m.Key] = m
		s.mu.Unlock()
		// Metadata is now visible; promote the staged blob on this node (if it
		// holds it). Done outside the lock so blob IO doesn't block readers.
		s.onCommit(m)
		return m
	case OpDelete:
		s.mu.Lock()
		if existing, ok := s.files[cmd.Key]; ok {
			existing.Deleted = true
			existing.Version++
			s.files[cmd.Key] = existing
		}
		s.mu.Unlock()
		return nil
	case OpRegisterNode:
		s.mu.Lock()
		s.nodes[cmd.NodeID] = cmd.NodeHTTP
		s.mu.Unlock()
		return nil
	default:
		return fmt.Errorf("fsm: unknown op %q", cmd.Op)
	}
}

// HashesInUse returns the set of blob hashes referenced by any live
// (non-deleted) file. Replica Repair uses it to identify orphaned blobs.
func (s *Store) HashesInUse() map[string]bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]bool)
	for _, m := range s.files {
		if !m.Deleted && m.Hash != "" {
			out[m.Hash] = true
		}
	}
	return out
}

// Nodes returns a copy of the node registry (id -> http address).
func (s *Store) Nodes() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]string, len(s.nodes))
	for k, v := range s.nodes {
		out[k] = v
	}
	return out
}

// Get returns live (non-deleted) metadata for a key.
func (s *Store) Get(key string) (FileMeta, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.files[key]
	if !ok || m.Deleted {
		return FileMeta{}, false
	}
	return m, true
}

// List returns all live metadata records.
func (s *Store) List() []FileMeta {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]FileMeta, 0, len(s.files))
	for _, m := range s.files {
		if !m.Deleted {
			out = append(out, m)
		}
	}
	return out
}

// snapshotData is the serialized form of the FSM state.
type snapshotData struct {
	Files map[string]FileMeta `json:"files"`
	Nodes map[string]string   `json:"nodes"`
}

// Snapshot captures a point-in-time copy of the state for log compaction.
func (s *Store) Snapshot() (raft.FSMSnapshot, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	data := snapshotData{
		Files: make(map[string]FileMeta, len(s.files)),
		Nodes: make(map[string]string, len(s.nodes)),
	}
	for k, v := range s.files {
		data.Files[k] = v
	}
	for k, v := range s.nodes {
		data.Nodes[k] = v
	}
	return &snapshot{data: data}, nil
}

// Restore rebuilds the FSM from a snapshot — used on startup, or when a
// follower has fallen too far behind to catch up from the log alone.
func (s *Store) Restore(rc io.ReadCloser) error {
	defer rc.Close()
	var data snapshotData
	if err := json.NewDecoder(rc).Decode(&data); err != nil {
		return err
	}
	if data.Files == nil {
		data.Files = make(map[string]FileMeta)
	}
	if data.Nodes == nil {
		data.Nodes = make(map[string]string)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files = data.Files
	s.nodes = data.Nodes
	return nil
}
