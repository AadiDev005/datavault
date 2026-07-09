import { ClusterView } from "../lib/useCluster";
import { Topology } from "../components/Topology";
import { Badge, Card, Dot, SectionTitle } from "../components/ui";

export function ClusterPage({
  cluster,
  burstKey,
  onFailover,
}: {
  cluster: ClusterView;
  burstKey: number;
  onFailover: () => void;
}) {
  const { nodes, leader, writeQuorum, quorumAlive } = cluster;

  return (
    <div className="flex flex-col gap-6">
      <header className="flex items-end justify-between">
        <div>
          <h1 className="font-display text-4xl text-neutral-100">Cluster</h1>
          <p className="mt-1 font-mono text-[11px] uppercase tracking-wider text-neutral-500">
            {nodes.filter((n) => n.up).length}/{nodes.length} nodes · write quorum {writeQuorum}
          </p>
        </div>
        <button
          onClick={onFailover}
          disabled={!leader}
          className="rounded-lg border border-state-err/40 bg-state-err/10 px-3 py-1.5 font-mono text-[11px] uppercase tracking-wider text-state-err transition-colors hover:bg-state-err/20 disabled:opacity-40"
        >
          Force leader failover
        </button>
      </header>

      {!quorumAlive && (
        <Card className="border-state-err/40 bg-state-err/5 p-4 text-sm text-state-err">
          Quorum lost — the cluster is refusing writes to protect consistency (CP by design).
        </Card>
      )}

      <Topology nodes={nodes} burstKey={burstKey} />

      <div>
        <SectionTitle>Nodes</SectionTitle>
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
          {nodes.map((n) => {
            const tone = !n.up ? "err" : n.state === "Leader" ? "leader" : "ok";
            return (
              <Card key={n.cfg.id} hover className="p-4">
                <div className="mb-3 flex items-center justify-between">
                  <div className="flex items-center gap-2">
                    <Dot tone={tone} pulse={n.state === "Leader"} />
                    <span className="text-sm font-semibold text-neutral-100">{n.cfg.id}</span>
                  </div>
                  <Badge tone={tone}>{n.state}</Badge>
                </div>
                <div className="grid grid-cols-2 gap-y-2 text-xs">
                  <span className="text-neutral-500">Term</span>
                  <span className="tabular text-right text-neutral-300">{n.term}</span>
                  <span className="text-neutral-500">Commit idx</span>
                  <span className="tabular text-right text-neutral-300">{n.commitIndex}</span>
                  <span className="text-neutral-500">Applied idx</span>
                  <span className="tabular text-right text-neutral-300">{n.appliedIndex}</span>
                  <span className="text-neutral-500">Blobs</span>
                  <span className="tabular text-right text-neutral-300">
                    {n.metrics?.storage.committed_blobs ?? "—"}
                  </span>
                  <span className="text-neutral-500">Endpoint</span>
                  <span className="tabular text-right text-neutral-500">
                    {n.cfg.base.replace("http://", "")}
                  </span>
                </div>
              </Card>
            );
          })}
        </div>
      </div>
    </div>
  );
}
