// Command datavault runs a single node of the DataVault distributed file
// system. A cluster is formed by bootstrapping one node and having the
// others join it.
//
//	# node 1 (bootstrap the cluster)
//	datavault -id node1 -raft 127.0.0.1:12001 -http 127.0.0.1:8001 -data ./data/node1 -bootstrap
//
//	# node 2 and 3 (join node 1)
//	datavault -id node2 -raft 127.0.0.1:12002 -http 127.0.0.1:8002 -data ./data/node2 -join 127.0.0.1:8001
//	datavault -id node3 -raft 127.0.0.1:12003 -http 127.0.0.1:8003 -data ./data/node3 -join 127.0.0.1:8001
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/adityatiwari/datavault/internal/api"
	"github.com/adityatiwari/datavault/internal/cluster"
)

func main() {
	var (
		id          = flag.String("id", "", "unique node id (required)")
		raftAddr    = flag.String("raft", "127.0.0.1:12000", "raft transport bind address")
		httpAddr    = flag.String("http", "127.0.0.1:8000", "http api address")
		dataDir     = flag.String("data", "", "data directory for WAL + snapshots (required)")
		bootstrap   = flag.Bool("bootstrap", false, "bootstrap a new cluster (first node only)")
		join        = flag.String("join", "", "http address of an existing member to join")
		encKey      = flag.String("encryption-key", "", "passphrase for AES-256 encryption at rest (empty = plaintext)")
		apiToken    = flag.String("api-token", "", "if set, client endpoints require 'Authorization: Bearer <token>'")
		allowOrigin = flag.String("allow-origin", "*", "CORS Access-Control-Allow-Origin")
		repairEvery = flag.Duration("repair-interval", 10*time.Second, "how often Replica Repair runs")
	)
	flag.Parse()

	if *id == "" || *dataDir == "" {
		flag.Usage()
		log.Fatal("-id and -data are required")
	}

	// Derive a 32-byte AES key from the passphrase, if provided.
	var key []byte
	if *encKey != "" {
		sum := sha256.Sum256([]byte(*encKey))
		key = sum[:]
	}

	node, err := cluster.NewNode(cluster.Config{
		NodeID:         *id,
		RaftAddr:       *raftAddr,
		HTTPAddr:       *httpAddr,
		DataDir:        *dataDir,
		Bootstrap:      *bootstrap,
		EncryptionKey:  key,
		RepairInterval: *repairEvery,
	})
	if err != nil {
		log.Fatalf("[%s] start node: %v", *id, err)
	}

	srv := api.New(node, api.Options{AllowOrigin: *allowOrigin, APIToken: *apiToken})
	httpServer := &http.Server{Addr: *httpAddr, Handler: srv.Routes()}
	go func() {
		log.Printf("[%s] http api listening on %s", *id, *httpAddr)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("[%s] http server: %v", *id, err)
		}
	}()

	if *join != "" {
		if err := joinCluster(*join, *id, *raftAddr, *httpAddr); err != nil {
			log.Fatalf("[%s] join cluster via %s: %v", *id, *join, err)
		}
		log.Printf("[%s] join request accepted by %s", *id, *join)
	}

	// Block until interrupted, then shut down cleanly.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	log.Printf("[%s] shutting down", *id)
	_ = node.Close()
}

// joinCluster POSTs a join request to an existing member, retrying because
// the leader may not have been elected yet when a follower starts.
func joinCluster(leaderHTTP, id, raftAddr, httpAddr string) error {
	body, _ := json.Marshal(map[string]string{
		"id": id, "raft_addr": raftAddr, "http_addr": httpAddr,
	})
	var lastErr error
	for i := 0; i < 15; i++ {
		resp, err := http.Post("http://"+leaderHTTP+"/join", "application/json", bytes.NewReader(body))
		if err != nil {
			lastErr = err
			time.Sleep(time.Second)
			continue
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return nil
		}
		lastErr = fmt.Errorf("leader returned %s", resp.Status)
		time.Sleep(time.Second)
	}
	return lastErr
}
