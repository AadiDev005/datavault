# DataVault — Design & Correctness Contract

This document states the invariants first. Everything else — Raft, quorum
replication, staging, background repair — exists to preserve them. When
evaluating any feature or change, ask: *does it uphold these invariants?*

---

## Fault model

- A 3-node cluster tolerates **one node failure** (`f = 1`, crash-fault, not
  Byzantine — nodes fail by stopping, not by lying).
- Safety is guaranteed within this model. Simultaneous double failure is out
  of scope; **Replica Repair** shrinks that exposure window by restoring the
  full replication factor quickly.

## The core invariant

> **A file is *committed* only when:**
> 1. a **write quorum** of blob replicas (2 of 3) has **durably persisted and
>    checksum-verified** the blob, **and**
> 2. a **Raft majority** has committed the file's metadata entry.
>
> Durability is established (1) *before* visibility (2). **Replica Repair**
> asynchronously restores the configured replication factor (RF=3).

Three separate concepts, deliberately not conflated:

| Concept | Established by | Means |
|---|---|---|
| **Durability** | write-quorum blob ACKs | enough copies physically exist on disk |
| **Visibility** | Raft majority commit | the file is readable cluster-wide |
| **Healing** | Replica Repair (async) | RF is restored to the target |

## Why durability precedes visibility (the ordering argument)

Committing metadata first would allow this state: metadata committed, then a
follower crashes and the blob transfer fails → **metadata points at data that
doesn't exist**. Forbidden. Blob quorum happens *before* the Raft proposal, so
we never create metadata for data that isn't already durable on a quorum.

### Failure asymmetry — always fail toward leaking, never toward losing

| Case | State | Result | Severity |
|---|---|---|---|
| A | blob exists, metadata absent | orphan blob | storage leak — **recoverable, GC'd** |
| B | metadata exists, blob absent | file listed but unreadable | **permanent corruption** |

The design makes **Case B unreachable** and lets Case A happen freely, because
Case A is cheap to clean up.

---

## Two kinds of "metadata" (do not conflate)

1. **Authoritative file metadata** — lives in the Raft FSM (`internal/fsm`).
   The cluster's single source of truth for *does this file exist, what hash,
   what version, which replicas*. Created only by a committed Raft entry.
2. **Local blob inventory / staging records** — per-node, not replicated via
   Raft. Answers *does this node physically hold blob `H`, and is it staged or
   committed?* This is what a node ACKs against, and what Replica Repair diffs.

At blob-ACK time the authoritative FSM entry **does not exist yet** — that is
the whole point of the ordering. The ACK is against the local inventory.

## Content addressing

Blob id = **SHA-256 of content**. Consequences we rely on:
- Re-transfer during repair, retried ACKs, and duplicate uploads are all
  **idempotent** and naturally deduplicated.
- Blobs are never versioned; **versioning lives entirely in file metadata**.
- "Repair" reduces to: *does node X hold blob `H`? if not, stream it and verify.*

---

## Write path (upload)

```
Client
  │
  ▼
Leader receives upload, computes hash H
  │
  ▼
Leader STAGES blob locally  (staging record, with a lease/TTL — not visible)
  │
  ▼
Leader streams blob to followers
  │
  ▼
Followers each: receive → write → fsync → checksum-verify → record in local
                inventory (staged) → send DURABLE ACK
  │
  ▼
Leader waits for a WRITE QUORUM of durable ACKs (2 of 3)
  │
  ▼
Leader proposes Raft entry {key, hash, size, owner, version, locations}
  │
  ▼
Raft MAJORITY commit  →  metadata becomes VISIBLE  →  upload succeeds
  │
  ▼
Replica Repair asynchronously restores RF=3
```

### Durable ACK — precise definition

A replica ACKs a staged blob **only after**:
`received → written to disk → fsync completed → checksum verified → recorded in
local inventory`. A RAM-only ACK is invalid: a power loss right after would
lose the blob while the leader believes it durable.

### Blob lifecycle

```
staged (not visible, lease active)
   → quorum durable ACKs
   → Raft commit
   → committed (visible)
   → [Replica Repair] → fully replicated (RF=3)
```

If a staged blob's lease expires with **no** committed metadata referencing it,
it is an orphan (Case A) and Replica Repair reclaims it.

### Failure: leader crashes mid-upload

Suppose the leader stages the blob, replicates it to a peer, then dies **before
proposing the Raft entry**. State: one or more peers hold a *staged* blob; no
committed metadata references it; the client received no success response.

This is safe by construction:
- **No dangling metadata** — the metadata was never committed, so nothing points
  at the (partial) upload. Case B is unreachable.
- **The staged blobs are Case-A orphans** — Replica Repair's GC reclaims them
  once their staging lease expires.
- **Retry is idempotent** — the client re-uploads to the new leader; because the
  blob id is the content hash, a re-stage of identical bytes de-duplicates.

Nothing special is required; the invariant + staging lease + content addressing
handle it.

---

## Replica Repair (Anti-Entropy)

Not "background replication as an afterthought" — a first-class subsystem that
continuously drives the cluster toward the invariant's RF target and cleans up.

Responsibilities:
```
compare local inventories against committed FSM locations
  → find under-replicated blobs      → transfer to nodes missing them → verify checksum
  → find expired staged orphans      → reclaim (GC)
  → find blobs with no live metadata → reclaim (GC)
  → re-sync nodes returning from downtime (receive blobs missed while offline)
```
This is what lets uploads succeed on a write quorum (not all nodes) while the
cluster still converges to RF=3 — and what keeps a restarted/late node from
permanently missing historical blobs.

---

## Read path & consistency model

**Reads are linearizable by default.** Metadata reads go to the leader (a
follower transparently proxies to it), so a read always reflects the latest
committed state — "writes are linearizable, reads are linearizable," full stop.
This deliberately avoids the follower-read rabbit hole (lease reads, ReadIndex,
read barriers).

Content addressing gives one thing for free: the *blob bytes* for a given hash
are immutable, so once the leader has resolved the authoritative hash, the bytes
may be served from **any** replica (verified by that hash). Only *metadata*
needs consensus, not blob content.

A client may opt into a local, possibly-stale read with `?consistency=eventual`
(served from the local FSM/blob store) — useful for load-spreading dashboards.

## Replica state vs. consensus metadata (Option D)

Two distinct concepts, kept separate rather than overloaded into one field:

- **Consensus metadata** (immutable): `{key, version, hash, commit_replicas}` —
  what was durable at commit time. Never rewritten by maintenance.
- **Live replica state**: which nodes hold a blob *right now*. Maintained by a
  periodic inventory exchange between nodes (Replica Repair polls each peer's
  `/internal/inventory`), cached locally. `/cluster/status` computes
  `live_replicas` / `under_replicated` from this view.

This avoids both turning repair into consensus writes *and* fanning out a query
across all nodes on every read: the view is refreshed on an interval (amortized
O(N)), the way production systems maintain a cluster/OSD map.

---

## Observability (metrics the design demands)

Cluster/consensus: `state`, `leader`, `term`, `commit_index`, `applied_index`,
`replication_lag`, `leader_changes`, `snapshot_count`, `wal_size`.

Storage/replication health: `replication_factor`, `under_replicated_blobs`,
`pending_repairs`, `repair_queue_length`, `repair_throughput`,
`checksum_failures`, `orphan_blobs`, `storage_usage_per_node`.

---

## Availability posture (CP, by design — not a limitation)

DataVault chooses **consistency over availability**. With 3 nodes it tolerates
one failure; lose the majority and it **refuses writes** rather than risk
divergence. This is the direct, intended consequence of using Raft: a single
linearizable history, no split brain, no conflicting writes. A system that
accepts writes during a partition is a *different* design (Dynamo-style quorums
with conflict resolution), not a bug in this one.

## Versioning scope

Each write bumps `version` and points metadata at the new content hash. Only the
**latest** version's blob is retained; superseded hashes become unreferenced and
are GC'd. Retaining full version *history* would require metadata to hold a list
of hashes and mark them all in-use — a deliberate future choice, not implemented.

## Known limitations (honest scope)

- **Inter-node transfer is plaintext and unauthenticated.** Blobs and
  `/internal/` endpoints assume a trusted private network; TLS/mTLS is future
  work. Stated so no one mistakes this for a hardened deployment.
- **Inventory exchange sends full hash lists.** Fine at prototype scale; a
  production system would exchange digests/Merkle summaries instead.

## Explicit non-goals

Byzantine fault tolerance, dynamic membership (joint consensus — a project unto
itself, demoted to stretch), erasure coding, configurable RF beyond 3, and any
"production-grade / N-nines" claim. This is a **prototype implementing a
production-inspired architecture**, and the README says exactly that.
