import { ClusterView } from "../lib/useCluster";
import { Page } from "../components/Sidebar";
import { Topology } from "../components/Topology";
import { AnimatedNumber } from "../components/AnimatedNumber";
import { Card, Dot, Reveal, SectionTitle, Stat } from "../components/ui";
import { bytes } from "../lib/format";

export function Overview({
  cluster,
  burstKey,
  goto,
}: {
  cluster: ClusterView;
  burstKey: number;
  goto: (p: Page) => void;
}) {
  const { nodes, leader, files, healthy } = cluster;
  const followers = nodes.filter((n) => n.up && n.state === "Follower").length;
  const fullyReplicated = files.filter((f) => !f.under_replicated).length;
  const replPct = files.length ? Math.round((fullyReplicated / files.length) * 100) : 100;
  const totalSize = files.reduce((a, f) => a + f.size, 0);

  return (
    <div className="flex flex-col gap-8">
      <Reveal>
        <header>
          <div className="mb-2 flex items-center gap-2 font-mono text-[10px] uppercase tracking-[0.2em] text-neutral-600">
            <Dot tone={healthy ? "ok" : "err"} pulse={!healthy} />
            distributed storage · raft consensus
          </div>
          <h1 className="font-display text-5xl leading-[1.05] text-neutral-100">
            {healthy ? "Cluster healthy." : "Cluster degraded."}
          </h1>
          <p className="mt-2 text-sm text-neutral-500">
            {leader ? `Led by ${leader.cfg.id}, replicating across ${nodes.length} nodes.` : "Electing a leader…"}
          </p>
        </header>
      </Reveal>

      <Reveal delay={0.06}>
        <Card>
          <div className="grid grid-cols-2 divide-x divide-white/[0.06] sm:grid-cols-3 lg:grid-cols-6 [&>*:nth-child(n+4)]:border-t [&>*:nth-child(n+4)]:border-white/[0.06] lg:[&>*]:border-t-0">
            <Stat label="Leader" value={leader?.cfg.id ?? "—"} tone="leader" />
            <Stat label="Followers" value={<AnimatedNumber value={followers} />} sub="in sync" tone="ok" />
            <Stat label="Consensus" value={leader ? "Healthy" : "Electing"} tone={leader ? "ok" : "warn"} />
            <Stat
              label="Replication"
              value={<AnimatedNumber value={replPct} format={(n) => `${n}%`} />}
              sub={`${fullyReplicated}/${files.length || 0} at full RF`}
              tone={replPct === 100 ? "ok" : "warn"}
            />
            <Stat label="Files" value={<AnimatedNumber value={files.length} />} />
            <Stat label="Stored" value={bytes(totalSize)} sub="logical" />
          </div>
        </Card>
      </Reveal>

      <div className="grid grid-cols-1 gap-6 lg:grid-cols-3">
        <Reveal delay={0.12} className="lg:col-span-2">
          <SectionTitle
            right={
              <button onClick={() => goto("cluster")} className="font-mono text-[10px] uppercase tracking-wider text-neutral-500 hover:text-neutral-300">
                open →
              </button>
            }
          >
            Topology
          </SectionTitle>
          <Topology nodes={nodes} burstKey={burstKey} />
        </Reveal>

        <Reveal delay={0.18}>
          <SectionTitle
            right={
              <button onClick={() => goto("activity")} className="font-mono text-[10px] uppercase tracking-wider text-neutral-500 hover:text-neutral-300">
                all →
              </button>
            }
          >
            Recent activity
          </SectionTitle>
          <Card className="p-1.5">
            <ul className="flex flex-col">
              {cluster.events.slice(0, 8).map((e) => (
                <li key={e.id} className="flex items-center gap-3 rounded-xl px-3 py-2.5">
                  <Dot tone={e.kind === "node-down" ? "err" : e.kind === "election" ? "leader" : e.kind === "upload" ? "ok" : "muted"} />
                  <span className="flex-1 truncate text-sm text-neutral-300">{e.text}</span>
                  <span className="tabular font-mono text-[10px] text-neutral-600">{e.at}</span>
                </li>
              ))}
              {cluster.events.length === 0 && (
                <li className="px-3 py-8 text-center font-mono text-[11px] uppercase tracking-wider text-neutral-700">
                  watching for events…
                </li>
              )}
            </ul>
          </Card>
        </Reveal>
      </div>
    </div>
  );
}
