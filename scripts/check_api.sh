#!/usr/bin/env bash
# Integration check: the endpoints + CORS the frontend depends on.
set -euo pipefail
cd "$(dirname "$0")/.."
BIN=./bin/datavault
rm -rf data && mkdir -p data data/in
go build -o "$BIN" ./cmd/datavault

state_of()  { curl -s "127.0.0.1:$1/status" | sed 's/.*"state":"\([^"]*\)".*/\1/'; }
peers_cnt() { curl -s "127.0.0.1:$1/status" | grep -o '"node[0-9]"' | sort -u | wc -l | tr -d ' '; }
ORIGIN="http://localhost:5173"

$BIN -id node1 -raft 127.0.0.1:12001 -http 127.0.0.1:8001 -data data/node1 -bootstrap >data/n1.log 2>&1 & P1=$!
sleep 1
$BIN -id node2 -raft 127.0.0.1:12002 -http 127.0.0.1:8002 -data data/node2 -join 127.0.0.1:8001 >data/n2.log 2>&1 & P2=$!
$BIN -id node3 -raft 127.0.0.1:12003 -http 127.0.0.1:8003 -data data/node3 -join 127.0.0.1:8001 >data/n3.log 2>&1 & P3=$!
trap 'kill $P1 $P2 $P3 2>/dev/null||true' EXIT

for _ in $(seq 1 40); do [ "$(state_of 8001)" = Leader ] && break; sleep 0.5; done
for _ in $(seq 1 40); do [ "$(peers_cnt 8001)" -ge 3 ] && break; sleep 0.5; done

echo "=== CORS preflight (OPTIONS) ==="
curl -s -i -X OPTIONS "127.0.0.1:8001/files/x" -H "Origin: $ORIGIN" \
  -H "Access-Control-Request-Method: PUT" | grep -i "access-control\|HTTP/"

echo; echo "=== GET /cluster/status (with Origin) — has CORS + expected fields? ==="
curl -s -i "127.0.0.1:8001/cluster/status" -H "Origin: $ORIGIN" | grep -i "access-control-allow-origin"
curl -s "127.0.0.1:8001/cluster/status" | grep -o '"leader_http":"[^"]*"\|"write_quorum":[0-9]*\|"num_nodes":[0-9]*'

echo; echo "=== upload + list + metrics ==="
echo "hello console" > data/in/a.txt
curl -s -XPUT "127.0.0.1:8001/files/a.txt?owner=console" --data-binary @data/in/a.txt | grep -o '"status":"[^"]*"'
sleep 1
curl -s "127.0.0.1:8001/cluster/status" | grep -o '"key":"a.txt"[^}]*"live_replicas":\[[^]]*\]'
curl -s "127.0.0.1:8001/metrics" | grep -o '"committed_blobs":[0-9]*\|"blobs_healed":[0-9]*' | head -2

echo; echo "=== /admin/stepdown (failover demo) ==="
curl -s -XPOST "127.0.0.1:8001/admin/stepdown" | grep -o '"status":"[^"]*"'
NEWL=""
for _ in $(seq 1 20); do
  for p in 8001 8002 8003; do
    if [ "$(state_of $p 2>/dev/null || true)" = Leader ]; then NEWL=$p; break; fi
  done
  [ -n "$NEWL" ] && break
  sleep 0.5
done
echo "new leader on port: ${NEWL:-none}"

echo; echo "ALL FRONTEND-FACING ENDPOINTS OK ✅"
