#!/usr/bin/env bash
# Start a persistent local 3-node cluster (for the live console).
set -euo pipefail
cd "$(dirname "$0")/.."
BIN=./bin/datavault
mkdir -p data
go build -o "$BIN" ./cmd/datavault

R="-repair-interval 3s"
"$BIN" -id node1 -raft 127.0.0.1:12001 -http 127.0.0.1:8001 -data data/node1 -bootstrap $R >data/n1.log 2>&1 &
sleep 1
"$BIN" -id node2 -raft 127.0.0.1:12002 -http 127.0.0.1:8002 -data data/node2 -join 127.0.0.1:8001 $R >data/n2.log 2>&1 &
"$BIN" -id node3 -raft 127.0.0.1:12003 -http 127.0.0.1:8003 -data data/node3 -join 127.0.0.1:8001 $R >data/n3.log 2>&1 &
wait
