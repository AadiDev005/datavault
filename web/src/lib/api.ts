// API layer for the DataVault operations console. All calls are plain fetch
// against the cluster's HTTP API (CORS is enabled server-side). Reads default
// to the leader for linearizability; we pass ?consistency=eventual only when we
// explicitly want to see a *specific* node's local view.

export interface NodeCfg {
  id: string;
  base: string; // e.g. http://127.0.0.1:8001
}

// Default local 3-node cluster. Override with VITE_NODES="id@base,id@base,...".
const parseNodes = (): NodeCfg[] => {
  const env = (import.meta as any).env?.VITE_NODES as string | undefined;
  if (env) {
    return env.split(",").map((s) => {
      const [id, base] = s.split("@");
      return { id: id.trim(), base: base.trim() };
    });
  }
  return [
    { id: "node1", base: "http://127.0.0.1:8001" },
    { id: "node2", base: "http://127.0.0.1:8002" },
    { id: "node3", base: "http://127.0.0.1:8003" },
  ];
};

export const NODES: NodeCfg[] = parseNodes();

export interface FileHealth {
  key: string;
  hash: string;
  size: number;
  version: number;
  commit_replicas: string[];
  live_replicas: string[];
  replica_count: number;
  desired_rf: number;
  under_replicated: boolean;
}

export interface ClusterStatus {
  id: string;
  state: "Leader" | "Follower" | "Candidate" | string;
  leader_addr: string;
  leader_http: string;
  term: string;
  commit_index: string;
  applied_index: string;
  num_nodes: number;
  write_quorum: number;
  nodes: Record<string, string>;
  files: FileHealth[];
}

export interface Metrics {
  node: {
    id: string;
    state: string;
    leader_http: string;
    term: string;
    commit_index: string;
    applied_index: string;
    last_log_index: string;
  };
  cluster: { num_nodes: number; write_quorum: number };
  storage: { committed_blobs: number; staged_blobs: number };
  repair: {
    last_run_unix: number;
    runs: number;
    blobs_healed: number;
    orphans_collected: number;
    under_replicated_now: number;
    committed_blobs: number;
    staged_blobs: number;
  };
}

const withTimeout = (ms: number) => {
  const c = new AbortController();
  setTimeout(() => c.abort(), ms);
  return c.signal;
};

export async function fetchStatus(base: string): Promise<ClusterStatus | null> {
  try {
    const r = await fetch(`${base}/cluster/status`, { signal: withTimeout(1500) });
    if (!r.ok) return null;
    return (await r.json()) as ClusterStatus;
  } catch {
    return null;
  }
}

export async function fetchMetrics(base: string): Promise<Metrics | null> {
  try {
    const r = await fetch(`${base}/metrics`, { signal: withTimeout(1500) });
    if (!r.ok) return null;
    return (await r.json()) as Metrics;
  } catch {
    return null;
  }
}

const httpURL = (hostPort: string) =>
  hostPort.startsWith("http") ? hostPort : `http://${hostPort}`;

export async function uploadFile(
  leaderHTTP: string,
  key: string,
  file: File,
): Promise<{ ok: boolean; message: string }> {
  try {
    const r = await fetch(
      `${httpURL(leaderHTTP)}/files/${encodeURIComponent(key)}?owner=console`,
      { method: "PUT", body: file },
    );
    const text = await r.text();
    return { ok: r.ok, message: text };
  } catch (e: any) {
    return { ok: false, message: String(e) };
  }
}

export async function deleteFile(leaderHTTP: string, key: string): Promise<boolean> {
  try {
    const r = await fetch(`${httpURL(leaderHTTP)}/files/${encodeURIComponent(key)}`, {
      method: "DELETE",
    });
    return r.ok;
  } catch {
    return false;
  }
}

// Download a specific node's local copy (proves that node holds the blob).
export function downloadURL(base: string, key: string): string {
  return `${base}/files/${encodeURIComponent(key)}/content?consistency=eventual`;
}

export async function stepdown(leaderHTTP: string): Promise<boolean> {
  try {
    const r = await fetch(`${httpURL(leaderHTTP)}/admin/stepdown`, { method: "POST" });
    return r.ok;
  } catch {
    return false;
  }
}
