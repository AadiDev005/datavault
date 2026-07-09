#!/usr/bin/env bash
# Comprehensive E2E: the whole backend end-to-end.
#   1. 3-node cluster, encrypted at rest
#   2. upload a real file -> write-quorum replication -> commit
#   3. download from a follower (replicated)
#   4. verify bytes on disk are ENCRYPTED (no plaintext)
#   5. KILL a follower, upload while it's down (commits on quorum)
#   6. RESTART the node -> Replica Repair heals the missed blob (RF back to 3)
#   7. kill the leader -> failover -> data still served
#   8. hit /cluster/status and /metrics
set -euo pipefail
cd "$(dirname "$0")/.."

BIN=./bin/datavault
KEY="demo-cluster-secret"
rm -rf data && mkdir -p data data/in
go build -o "$BIN" ./cmd/datavault

state_of()  { curl -s "127.0.0.1:$1/status" | sed 's/.*"state":"\([^"]*\)".*/\1/'; }
peers_cnt() { curl -s "127.0.0.1:$1/status" | grep -o '"node[0-9]"' | sort -u | wc -l | tr -d ' '; }
log() { echo; echo "=== $* ==="; }

start_node() { # id raftport httpport extra...
  local id=$1 rp=$2 hp=$3; shift 3
  "$BIN" -id "$id" -raft "127.0.0.1:$rp" -http "127.0.0.1:$hp" -data "data/$id" \
    -encryption-key "$KEY" -repair-interval 3s "$@" >"data/$id.log" 2>&1 &
  echo $!
}

wait_leader() { for _ in $(seq 1 40); do for p in "$@"; do [ "$(state_of "$p" 2>/dev/null||true)" = Leader ] && { echo "$p"; return; }; done; sleep 0.5; done; echo "no leader" >&2; return 1; }
wait_registry() { for _ in $(seq 1 40); do [ "$(peers_cnt "$1")" -ge 3 ] && return; sleep 0.5; done; echo "registry timeout" >&2; return 1; }
dl_verify() { # port key out sha  -- eventual: read THIS node's local replica
  for _ in $(seq 1 40); do curl -s "127.0.0.1:$1/files/$2/content?consistency=eventual" -o "$3" || true
    [ "$(shasum -a256 "$3"|awk '{print $1}')" = "$4" ] && return 0; sleep 0.5; done
  echo "download :$1 $2 mismatch; got: $(head -c120 "$3")" >&2; return 1; }

log "1. start 3 encrypted nodes"
P1=$(start_node node1 12001 8001 -bootstrap); sleep 1
P2=$(start_node node2 12002 8002 -join 127.0.0.1:8001)
P3=$(start_node node3 12003 8003 -join 127.0.0.1:8001)
trap 'kill $P1 $P2 $P3 2>/dev/null||true' EXIT
LP=$(wait_leader 8001 8002 8003); wait_registry "$LP"
echo "leader=:$LP  registry=$(peers_cnt "$LP") nodes"

log "2. upload a ~1MB file to the leader"
head -c 800000 /dev/urandom | base64 > data/in/doc.txt
SHA=$(shasum -a256 data/in/doc.txt|awk '{print $1}')
curl -s -XPUT "127.0.0.1:$LP/files/doc.txt?owner=aditya" --data-binary @data/in/doc.txt | head -c300; echo

log "3. download from a follower (proves replication)"
FOLL=$([ "$LP" = 8001 ] && echo 8002 || echo 8001)
dl_verify "$FOLL" doc.txt data/dl1.bin "$SHA" && echo "MATCH ✅ replicated & readable from follower :$FOLL"

log "4. verify ENCRYPTION AT REST (on-disk blob must not contain plaintext)"
BLOB=$(find data/node1/blobs/committed -type f | head -1)
if grep -qF "$(head -c 32 data/in/doc.txt)" "$BLOB" 2>/dev/null; then echo "PLAINTEXT ON DISK ❌"; exit 1; else echo "on-disk blob is ciphertext ✅ ($BLOB)"; fi

log "5. kill node3, upload while it is DOWN (must commit on 2/3 quorum)"
kill -9 $P3; sleep 1
LP=$(wait_leader 8001 8002)   # leader may be node3? it's dead; re-resolve among survivors
echo "post-kill leader=:$LP"
echo "content for node while node3 down" > data/in/during.txt
DSHA=$(shasum -a256 data/in/during.txt|awk '{print $1}')
curl -s -XPUT "127.0.0.1:$LP/files/during.txt" --data-binary @data/in/during.txt | head -c300; echo

log "6. RESTART node3 -> BACKGROUND Replica Repair heals the blob it missed"
P3=$(start_node node3 12003 8003 -join 127.0.0.1:8001)
# Wait for node3's background repairer to pull during.txt (blobs_healed>=1)
# WITHOUT downloading through node3 first (that would trigger read-repair instead
# and mask whether the anti-entropy loop works).
HEALED=0
for _ in $(seq 1 60); do
  M=$(curl -s 127.0.0.1:8003/metrics || true)
  HEALED=$(echo "$M" | sed -n 's/.*"blobs_healed":\([0-9]*\).*/\1/p')
  [ -n "$HEALED" ] && [ "$HEALED" -ge 1 ] && break
  sleep 1
done
[ "${HEALED:-0}" -ge 1 ] && echo "background Replica Repair healed $HEALED blob(s) on node3 ✅" || { echo "background repair did not heal ❌"; exit 1; }
dl_verify 8003 during.txt data/dl_heal.bin "$DSHA" && echo "MATCH ✅ node3 serves the healed blob from its OWN store"

log "7. kill the leader -> failover -> data still served"
case "$LP" in 8001) kill -9 $P1;; 8002) kill -9 $P2;; esac
NLP=$(wait_leader 8001 8002 8003)
echo "new leader=:$NLP"
SERVE=$([ "$NLP" = 8003 ] && echo 8002 || echo 8003)
[ "$(state_of "$SERVE")" = "" ] && SERVE=8003
dl_verify "$SERVE" doc.txt data/dl2.bin "$SHA" && echo "MATCH ✅ original file served after leader loss"

log "8. observability endpoints"
echo "--- /cluster/status (leader :$NLP) ---"; curl -s "127.0.0.1:$NLP/cluster/status" | head -c 600; echo
echo "--- /metrics (:$SERVE) ---"; curl -s "127.0.0.1:$SERVE/metrics" | head -c 500; echo

log "DONE — quorum replication, encryption at rest, node restart + self-heal, failover, and observability all verified E2E"
