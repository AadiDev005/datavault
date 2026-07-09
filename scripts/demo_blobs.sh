#!/usr/bin/env bash
# Phase 3 proof: real file upload with write-quorum replication, download from
# a follower (blob was replicated), failover, and download from a survivor.
set -euo pipefail
cd "$(dirname "$0")/.."

BIN=./bin/datavault
rm -rf data && mkdir -p data
go build -o "$BIN" ./cmd/datavault

state_of() { curl -s "127.0.0.1:$1/status" | sed 's/.*"state":"\([^"]*\)".*/\1/'; }
peers_count() { curl -s "127.0.0.1:$1/status" | grep -o '"node[0-9]"' | sort -u | wc -l | tr -d ' '; }
log() { echo "=== $* ==="; }

wait_for_leader_among() {
  for _ in $(seq 1 40); do
    for p in "$@"; do
      [ "$(state_of "$p" 2>/dev/null || true)" = "Leader" ] && { echo "$p"; return 0; }
    done
    sleep 0.5
  done
  echo "TIMED OUT waiting for leader" >&2; return 1
}

# Wait until the node at port $1 knows all 3 nodes in its registry.
wait_for_registry() {
  for _ in $(seq 1 40); do
    [ "$(peers_count "$1")" -ge 3 ] && return 0
    sleep 0.5
  done
  echo "TIMED OUT waiting for registry" >&2; return 1
}

# download_verify PORT KEY OUTFILE EXPECTED_SHA
# Retries because a follower is eventually consistent: its FSM may not have
# applied the metadata entry the instant the leader reports "committed".
download_verify() {
  local port="$1" key="$2" out="$3" want="$4"
  for _ in $(seq 1 40); do
    curl -s "127.0.0.1:$port/files/$key/content?consistency=eventual" -o "$out" || true
    if [ "$(shasum -a 256 "$out" | awk '{print $1}')" = "$want" ]; then
      return 0
    fi
    sleep 0.5
  done
  echo "download from :$port did not match after retries; got:" >&2
  head -c 200 "$out" >&2; echo >&2
  return 1
}

log "starting 3 nodes"
$BIN -id node1 -raft 127.0.0.1:12001 -http 127.0.0.1:8001 -data data/node1 -bootstrap >data/n1.log 2>&1 & P1=$!
sleep 1
$BIN -id node2 -raft 127.0.0.1:12002 -http 127.0.0.1:8002 -data data/node2 -join 127.0.0.1:8001 >data/n2.log 2>&1 & P2=$!
$BIN -id node3 -raft 127.0.0.1:12003 -http 127.0.0.1:8003 -data data/node3 -join 127.0.0.1:8001 >data/n3.log 2>&1 & P3=$!
trap 'kill $P1 $P2 $P3 2>/dev/null || true' EXIT

LP=$(wait_for_leader_among 8001 8002 8003)
log "leader on http port $LP; waiting for 3-node registry"
wait_for_registry "$LP"
echo "registry size: $(peers_count "$LP")"

# Make a real file with known content.
mkdir -p data/in
head -c 1000000 /dev/urandom | base64 > data/in/movie.txt   # ~1.3MB text blob
ORIG_SHA=$(shasum -a 256 data/in/movie.txt | awk '{print $1}')
log "uploading data/in/movie.txt (sha256=$ORIG_SHA) to leader :$LP"
curl -s -XPUT "127.0.0.1:$LP/files/movie.txt?owner=aditya" --data-binary @data/in/movie.txt | head -c 400; echo

# Download from a DIFFERENT node than the leader -> proves blob replicated.
FOLLOWER=$([ "$LP" = "8001" ] && echo 8002 || echo 8001)
log "downloading from a follower :$FOLLOWER -- proves blob replication"
download_verify "$FOLLOWER" movie.txt data/dl_follower.bin "$ORIG_SHA" \
  && echo "MATCH ✅ (follower served identical bytes)" || exit 1

log "KILLING THE LEADER (:$LP) to force failover"
case "$LP" in 8001) kill -9 $P1;; 8002) kill -9 $P2;; 8003) kill -9 $P3;; esac

SURV1=$([ "$LP" = "8001" ] && echo 8002 || echo 8001)
SURV2=$([ "$LP" = "8003" ] && echo 8002 || echo 8003)
NEWLP=$(wait_for_leader_among "$SURV1" "$SURV2")
log "new leader on http port $NEWLP"

log "downloading movie.txt from a SURVIVOR -- proves blob survived leader loss"
DLPORT=$([ "$NEWLP" = "$SURV1" ] && echo "$SURV2" || echo "$SURV1")
download_verify "$DLPORT" movie.txt data/dl_survivor.bin "$ORIG_SHA" \
  && echo "MATCH ✅ (survivor served identical bytes)" || exit 1

log "uploading a NEW file after failover via new leader :$NEWLP"
echo "post-failover content" > data/in/note.txt
N_SHA=$(shasum -a 256 data/in/note.txt | awk '{print $1}')
curl -s -XPUT "127.0.0.1:$NEWLP/files/note.txt" --data-binary @data/in/note.txt | head -c 300; echo
download_verify "$DLPORT" note.txt data/dl_note.bin "$N_SHA" \
  && echo "MATCH ✅ (new upload replicated post-failover)" || exit 1

log "DONE — upload, write-quorum replication, download, failover, and post-failover writes all verified"
