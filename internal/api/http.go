// Package api exposes the HTTP interface over a DataVault node.
//
// Client endpoints:
//
//	GET    /status                 node state, leadership, raft stats
//	POST   /join                   add a follower (leader only)
//	GET    /files                  list live file metadata
//	GET    /files/{key}            one file's metadata
//	PUT    /files/{key}            upload file content (leader only)
//	GET    /files/{key}/content    download file content (read-repairs locally)
//	DELETE /files/{key}            tombstone a file (leader only)
//
// Internal (node-to-node) endpoints:
//
//	PUT    /internal/blobs/{hash}  receive + durably stage a replicated blob
//	GET    /internal/blobs/{hash}  serve a locally held blob
//
// The write path follows DESIGN.md: the leader stages the blob, replicates it
// to peers, waits for a write quorum of durable+verified ACKs, and only then
// commits the metadata through Raft. Durability precedes visibility.
package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/raft"

	"github.com/adityatiwari/datavault/internal/cluster"
	"github.com/adityatiwari/datavault/internal/fsm"
)

const applyTimeout = 10 * time.Second

// Options configures cross-cutting HTTP behaviour.
type Options struct {
	AllowOrigin string // CORS Access-Control-Allow-Origin (default "*")
	APIToken    string // if set, client endpoints require "Authorization: Bearer <token>"
}

// Server serves the HTTP API for one node.
type Server struct {
	node   *cluster.Node
	client *http.Client
	opts   Options
}

// New returns a Server bound to a node.
func New(node *cluster.Node, opts Options) *Server {
	if opts.AllowOrigin == "" {
		opts.AllowOrigin = "*"
	}
	return &Server{
		node:   node,
		client: &http.Client{Timeout: 30 * time.Second},
		opts:   opts,
	}
}

// Routes returns the HTTP handler with CORS + auth middleware applied.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/status", s.handleStatus)
	mux.HandleFunc("/cluster/status", s.handleClusterStatus)
	mux.HandleFunc("/metrics", s.handleMetrics)
	mux.HandleFunc("/join", s.handleJoin)
	mux.HandleFunc("/files", s.handleFiles)
	mux.HandleFunc("/files/", s.handleFileByKey)
	mux.HandleFunc("/internal/blobs/", s.handleInternalBlob)
	mux.HandleFunc("/internal/inventory", s.handleInventory)
	mux.HandleFunc("/admin/stepdown", s.handleStepdown)
	return s.middleware(mux)
}

// POST /admin/stepdown — gracefully transfer leadership (UI failover demo).
func (s *Server) handleStepdown(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.node.Raft.State() != raft.Leader {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "not leader", "leader_addr": s.node.LeaderAddr(),
		})
		return
	}
	if err := s.node.TransferLeadership(); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "leadership transfer initiated"})
}

// proxyToLeader forwards a read to the leader for a linearizable result. It is
// a no-op (returns false) when this node is the leader, or when the client opts
// into eventual consistency with ?consistency=eventual (served locally, may be
// slightly stale). Blob *bytes* are safe to serve anywhere because they are
// content-addressed and immutable; only metadata needs the leader.
func (s *Server) proxyToLeader(w http.ResponseWriter, r *http.Request) bool {
	if s.node.Raft.State() == raft.Leader {
		return false
	}
	if r.URL.Query().Get("consistency") == "eventual" {
		return false
	}
	leader := s.node.LeaderHTTP()
	if leader == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "no leader"})
		return true
	}
	target, err := url.Parse("http://" + leader)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return true
	}
	httputil.NewSingleHostReverseProxy(target).ServeHTTP(w, r)
	return true
}

// middleware applies CORS to every request and (if configured) bearer-token
// auth to client-facing endpoints. Inter-node /internal/ endpoints are exempt;
// they assume a trusted network (see README non-goals).
func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", s.opts.AllowOrigin)
		w.Header().Set("Access-Control-Allow-Methods", "GET, PUT, POST, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if s.opts.APIToken != "" && !strings.HasPrefix(r.URL.Path, "/internal/") {
			if r.Header.Get("Authorization") != "Bearer "+s.opts.APIToken {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// GET /cluster/status — detailed cluster + per-file replication health.
func (s *Server) handleClusterStatus(w http.ResponseWriter, r *http.Request) {
	stats := s.node.Raft.Stats()
	nodes := s.node.FSM.Nodes()
	numNodes := len(nodes)

	// Option D (see DESIGN.md): report the immutable commit-time replica list
	// AND the live replica state separately, instead of overloading one field.
	type fileHealth struct {
		Key             string   `json:"key"`
		Hash            string   `json:"hash"`
		Size            int64    `json:"size"`
		Version         int      `json:"version"`
		CommitReplicas  []string `json:"commit_replicas"` // durable at commit time (immutable)
		LiveReplicas    []string `json:"live_replicas"`   // who holds it now (refreshed view)
		ReplicaCount    int      `json:"replica_count"`   // live count
		DesiredRF       int      `json:"desired_rf"`
		UnderReplicated bool     `json:"under_replicated"`
	}
	files := s.node.FSM.List()
	health := make([]fileHealth, 0, len(files))
	for _, m := range files {
		live := s.node.LiveReplicas(m.Hash)
		health = append(health, fileHealth{
			Key: m.Key, Hash: m.Hash, Size: m.Size, Version: m.Version,
			CommitReplicas: m.Replicas, LiveReplicas: live,
			ReplicaCount: len(live), DesiredRF: numNodes,
			UnderReplicated: len(live) < numNodes,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":            s.node.SelfID(),
		"state":         s.node.Raft.State().String(),
		"leader_addr":   s.node.LeaderAddr(),
		"leader_http":   s.node.LeaderHTTP(),
		"term":          stats["term"],
		"commit_index":  stats["commit_index"],
		"applied_index": stats["applied_index"],
		"num_nodes":     numNodes,
		"write_quorum":  s.node.WriteQuorum(),
		"nodes":         nodes,
		"files":         health,
	})
}

// GET /metrics — flat JSON metrics for dashboards/scraping.
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	stats := s.node.Raft.Stats()
	rs := s.node.RepairStats()
	writeJSON(w, http.StatusOK, map[string]any{
		"node": map[string]any{
			"id": s.node.SelfID(), "state": s.node.Raft.State().String(),
			"leader_addr": s.node.LeaderAddr(),
			"term":        stats["term"], "commit_index": stats["commit_index"],
			"applied_index": stats["applied_index"], "last_log_index": stats["last_log_index"],
		},
		"cluster": map[string]any{
			"num_nodes": len(s.node.FSM.Nodes()), "write_quorum": s.node.WriteQuorum(),
		},
		"storage": map[string]any{
			"committed_blobs": rs.CommittedBlobs, "staged_blobs": rs.StagedBlobs,
		},
		"repair": rs,
	})
}

// GET /status
func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"id":           s.node.SelfID(),
		"state":        s.node.Raft.State().String(),
		"leader_addr":  s.node.LeaderAddr(),
		"leader_http":  s.node.LeaderHTTP(),
		"write_quorum": s.node.WriteQuorum(),
		"peers":        s.node.Peers(),
		"stats":        s.node.Raft.Stats(),
	})
}

// POST /join {"id","raft_addr","http_addr"} — leader only.
func (s *Server) handleJoin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID       string `json:"id"`
		RaftAddr string `json:"raft_addr"`
		HTTPAddr string `json:"http_addr"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.ID == "" || req.RaftAddr == "" || req.HTTPAddr == "" {
		http.Error(w, "id, raft_addr and http_addr are required", http.StatusBadRequest)
		return
	}
	if err := s.node.Join(req.ID, req.RaftAddr); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	// Record the joiner's HTTP address so it can be reached for blob replication.
	if err := s.node.RegisterNode(req.ID, req.HTTPAddr); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "joined"})
}

// GET /files — list live metadata (linearizable via leader by default).
func (s *Server) handleFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.proxyToLeader(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, s.node.FSM.List())
}

// GET /internal/inventory — the committed blob hashes this node holds. Used by
// peers' Replica Repair to build the live replica-state view.
func (s *Server) handleInventory(w http.ResponseWriter, r *http.Request) {
	hashes, err := s.node.Blob.ListCommitted()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if hashes == nil {
		hashes = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"hashes": hashes})
}

// /files/{key} and /files/{key}/content
func (s *Server) handleFileByKey(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/files/")
	if rest == "" {
		http.Error(w, "key is required", http.StatusBadRequest)
		return
	}

	if strings.HasSuffix(rest, "/content") {
		key := strings.TrimSuffix(rest, "/content")
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// Resolve the authoritative metadata via the leader; the blob itself is
		// immutable so its bytes are then served from any replica.
		if s.proxyToLeader(w, r) {
			return
		}
		s.download(w, key)
		return
	}

	key := rest
	switch r.Method {
	case http.MethodGet:
		if s.proxyToLeader(w, r) {
			return
		}
		meta, ok := s.node.FSM.Get(key)
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, meta)
	case http.MethodPut:
		s.upload(w, r, key)
	case http.MethodDelete:
		s.applyCommand(w, fsm.Command{Op: fsm.OpDelete, Key: key})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// upload implements the DESIGN.md write path (leader only):
// stage locally -> replicate to peers -> wait for write-quorum durable ACKs ->
// commit metadata via Raft (which promotes the staged blob to committed).
func (s *Server) upload(w http.ResponseWriter, r *http.Request, key string) {
	if s.node.Raft.State() != raft.Leader {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "not leader", "leader_addr": s.node.LeaderAddr(),
		})
		return
	}

	// 1. Stage the blob locally, computing its content hash (durable + fsync'd).
	hash, size, err := s.node.Blob.StageComputingHash(r.Body)
	if err != nil {
		http.Error(w, "stage blob: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// 2. Replicate to all peers in parallel; collect durable ACKs.
	durable := []string{s.node.SelfID()} // self already durable
	var mu sync.Mutex
	var wg sync.WaitGroup
	for id, addr := range s.node.Peers() {
		wg.Add(1)
		go func(id, addr string) {
			defer wg.Done()
			if err := s.replicateBlob(addr, hash); err != nil {
				return // failed ACK; Replica Repair (later phase) will heal
			}
			mu.Lock()
			durable = append(durable, id)
			mu.Unlock()
		}(id, addr)
	}
	wg.Wait()

	// 3. Enforce the invariant: do NOT commit metadata unless a write quorum
	// of replicas durably holds the blob. Otherwise metadata could point at
	// data that isn't durable. The staged blob left behind is a benign orphan.
	quorum := s.node.WriteQuorum()
	if len(durable) < quorum {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error":   "insufficient durable replicas",
			"durable": len(durable), "required": quorum,
		})
		return
	}

	// 4. Commit metadata through Raft. On commit, every node holding the blob
	// promotes it from staged to committed (fsm onCommit hook).
	owner := r.URL.Query().Get("owner")
	meta := fsm.FileMeta{
		Key: key, Hash: hash, Size: size, Owner: owner,
		Replicas: durable, UpdatedAt: time.Now().UnixNano(),
	}
	s.applyCommand(w, fsm.Command{Op: fsm.OpPut, Meta: meta})
}

// replicateBlob streams a locally held blob to a peer and returns nil only on
// a durable, checksum-verified ACK (HTTP 200 from PUT /internal/blobs/{hash}).
func (s *Server) replicateBlob(peerHTTP, hash string) error {
	rc, err := s.node.Blob.Open(hash)
	if err != nil {
		return err
	}
	defer rc.Close()

	url := fmt.Sprintf("http://%s/internal/blobs/%s", peerHTTP, hash)
	req, err := http.NewRequest(http.MethodPut, url, rc)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("peer %s returned %s", peerHTTP, resp.Status)
	}
	return nil
}

// download serves file content, read-repairing the blob locally if this node
// doesn't hold it (fetch from a replica, verify checksum, then serve).
func (s *Server) download(w http.ResponseWriter, key string) {
	meta, ok := s.node.FSM.Get(key)
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	if !s.node.Blob.Has(meta.Hash) && !s.node.Blob.HasStaged(meta.Hash) {
		if err := s.fetchFromReplica(meta); err != nil {
			http.Error(w, "blob unavailable: "+err.Error(), http.StatusServiceUnavailable)
			return
		}
	}

	rc, err := s.node.Blob.Open(meta.Hash)
	if err != nil {
		http.Error(w, "blob unavailable", http.StatusServiceUnavailable)
		return
	}
	defer rc.Close()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Hash", meta.Hash)
	_, _ = io.Copy(w, rc)
}

// fetchFromReplica pulls a blob from a peer that holds it, verifying the
// checksum as it stages it locally (opportunistic read-repair).
func (s *Server) fetchFromReplica(meta fsm.FileMeta) error {
	for _, id := range meta.Replicas {
		if id == s.node.SelfID() {
			continue
		}
		addr, ok := s.node.PeerHTTP(id)
		if !ok {
			continue
		}
		url := fmt.Sprintf("http://%s/internal/blobs/%s", addr, meta.Hash)
		resp, err := s.client.Get(url)
		if err != nil {
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			continue
		}
		// StageVerifying enforces the checksum; a corrupt/mismatched copy is rejected.
		_, err = s.node.Blob.StageVerifying(meta.Hash, resp.Body)
		resp.Body.Close()
		if err != nil {
			continue
		}
		return s.node.Blob.Commit(meta.Hash)
	}
	return fmt.Errorf("no replica served blob %s", meta.Hash)
}

// PUT/GET /internal/blobs/{hash}
func (s *Server) handleInternalBlob(w http.ResponseWriter, r *http.Request) {
	hash := strings.TrimPrefix(r.URL.Path, "/internal/blobs/")
	if hash == "" {
		http.Error(w, "hash is required", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodPut:
		// Durably stage + verify the incoming blob. A successful return is the
		// durable ACK the leader's write quorum counts.
		if _, err := s.node.Blob.StageVerifying(hash, r.Body); err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "durable"})
	case http.MethodGet:
		rc, err := s.node.Blob.Open(hash)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		defer rc.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = io.Copy(w, rc)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// applyCommand submits a command to the Raft log (leader only).
func (s *Server) applyCommand(w http.ResponseWriter, cmd fsm.Command) {
	if s.node.Raft.State() != raft.Leader {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "not leader", "leader_addr": s.node.LeaderAddr(),
		})
		return
	}
	data, err := json.Marshal(cmd)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	f := s.node.Raft.Apply(data, applyTimeout)
	if err := f.Error(); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "committed", "result": f.Response()})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
