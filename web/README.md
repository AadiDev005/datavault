# DataVault Console

A native-feeling operations console for the DataVault distributed storage
cluster — not a CRUD dashboard. It makes the system's invisible behavior
visible: leader election, blob replication, consensus state, and self-healing.

Built with Vite + React + TypeScript + Tailwind + Framer Motion. It is a pure
client that talks to the cluster's HTTP API (CORS is enabled server-side), so
there is no backend of its own.

## Run it

1. Start a 3-node cluster (from the repo root, three terminals):
   ```bash
   make node1
   make node2
   make node3
   ```
2. Start the console:
   ```bash
   cd web
   npm install
   npm run dev        # http://localhost:5173
   ```

The console polls `127.0.0.1:8001/8002/8003` by default. Point it elsewhere with
`VITE_NODES="node1@http://host:port,node2@http://host:port,..."`.

## What each page shows

- **Overview** — cluster health at a glance: leader, followers, consensus,
  replication %, files, storage. Live topology + recent activity.
- **Cluster** — the animated topology (the crown marks the leader and *moves*
  when leadership changes; packets flow leader→followers). Per-node Raft state
  (term, commit/applied index). A **Force leader failover** button calls
  `/admin/stepdown` so you can watch re-election live.
- **Files** — drag-and-drop upload with a staged pipeline animation
  (Hashing → Streaming → Replicating → Consensus → Committed), and a Finder-style
  browser. Each file shows `commit_replicas` (immutable) vs `live_replicas`
  (current) — the Option D distinction.
- **Metrics** — live Raft + Replica Repair counters with sparklines.
- **Activity** — a timeline of cluster events (elections, uploads, node
  failures, rejoins), derived by diffing successive cluster snapshots.

## Demo flow for an interview

1. Overview → "Cluster Healthy", leader shown.
2. Files → drag a file in, watch the pipeline commit; see it appear with 3/3 replicas.
3. Cluster → hit **Force leader failover**, watch the crown move and the term bump.
4. Kill a node in its terminal (Ctrl-C) → watch it go offline on the topology,
   then restart it (`make nodeN`) and watch Replica Repair heal it in Metrics.
