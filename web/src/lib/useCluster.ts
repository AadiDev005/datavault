import { useCallback, useEffect, useRef, useState } from "react";
import {
  ClusterStatus,
  FileHealth,
  Metrics,
  NODES,
  NodeCfg,
  fetchMetrics,
  fetchStatus,
} from "./api";
import { clock } from "./format";

export type NodeState = "Leader" | "Follower" | "Candidate" | "Down";

export interface NodeView {
  cfg: NodeCfg;
  up: boolean;
  state: NodeState;
  term: string;
  commitIndex: string;
  appliedIndex: string;
  metrics: Metrics | null;
}

export interface ClusterEvent {
  id: number;
  at: string; // wall clock HH:MM:SS
  kind: "election" | "node-down" | "node-up" | "upload" | "repair" | "info";
  text: string;
}

export interface ClusterView {
  nodes: NodeView[];
  leader: NodeView | null;
  leaderHTTP: string | null;
  files: FileHealth[];
  numNodes: number;
  writeQuorum: number;
  quorumAlive: boolean;
  healthy: boolean;
  events: ClusterEvent[];
  loading: boolean;
  refresh: () => void;
}

const INTERVAL = 1000;

export function useCluster(): ClusterView {
  const [nodes, setNodes] = useState<NodeView[]>([]);
  const [files, setFiles] = useState<FileHealth[]>([]);
  const [meta, setMeta] = useState({ numNodes: NODES.length, writeQuorum: Math.floor(NODES.length / 2) + 1 });
  const [events, setEvents] = useState<ClusterEvent[]>([]);
  const [loading, setLoading] = useState(true);

  const prev = useRef<{ leaderId?: string; up: Record<string, boolean>; fileKeys: Set<string> }>({
    up: {},
    fileKeys: new Set(),
  });
  const evtId = useRef(0);

  const pushEvent = useCallback((kind: ClusterEvent["kind"], text: string) => {
    setEvents((e) => [{ id: evtId.current++, at: clock(), kind, text }, ...e].slice(0, 60));
  }, []);

  const poll = useCallback(async () => {
    const results = await Promise.all(
      NODES.map(async (cfg) => {
        const [status, metrics] = await Promise.all([fetchStatus(cfg.base), fetchMetrics(cfg.base)]);
        return { cfg, status, metrics };
      }),
    );

    const views: NodeView[] = results.map(({ cfg, status, metrics }) => ({
      cfg,
      up: !!status,
      state: (status?.state as NodeState) ?? "Down",
      term: status?.term ?? "—",
      commitIndex: status?.commit_index ?? "—",
      appliedIndex: status?.applied_index ?? "—",
      metrics,
    }));

    // Authoritative view comes from the node currently reporting Leader; fall
    // back to any reachable node for topology while an election is in progress.
    const leaderRes = results.find((r) => r.status?.state === "Leader");
    const anyRes = leaderRes ?? results.find((r) => r.status);
    const status: ClusterStatus | undefined = anyRes?.status ?? undefined;

    if (status) {
      setFiles(status.files ?? []);
      setMeta({ numNodes: status.num_nodes, writeQuorum: status.write_quorum });
    }

    // --- derive events by diffing against the previous snapshot ---
    const p = prev.current;
    const leaderId = leaderRes?.cfg.id;
    if (leaderId && leaderId !== p.leaderId) {
      pushEvent("election", p.leaderId ? `Leader changed → ${leaderId}` : `Leader elected → ${leaderId}`);
    }
    for (const v of views) {
      const was = p.up[v.cfg.id];
      if (was === true && !v.up) pushEvent("node-down", `${v.cfg.id} went offline`);
      if (was === false && v.up) pushEvent("node-up", `${v.cfg.id} rejoined`);
    }
    if (status) {
      const keys = new Set(status.files.map((f) => f.key));
      for (const k of keys) if (!p.fileKeys.has(k)) pushEvent("upload", `Committed ${k}`);
      prev.current.fileKeys = keys;
    }
    prev.current.leaderId = leaderId;
    prev.current.up = Object.fromEntries(views.map((v) => [v.cfg.id, v.up]));

    setNodes(views);
    setLoading(false);
  }, [pushEvent]);

  useEffect(() => {
    poll();
    const t = setInterval(poll, INTERVAL);
    return () => clearInterval(t);
  }, [poll]);

  const leader = nodes.find((n) => n.state === "Leader") ?? null;
  const aliveCount = nodes.filter((n) => n.up).length;
  const quorumAlive = aliveCount >= meta.writeQuorum;

  return {
    nodes,
    leader,
    leaderHTTP: leader?.cfg.base ?? null,
    files,
    numNodes: meta.numNodes,
    writeQuorum: meta.writeQuorum,
    quorumAlive,
    healthy: !!leader && quorumAlive,
    events,
    loading,
    refresh: poll,
  };
}
