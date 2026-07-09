import { useEffect, useRef, useState } from "react";
import { ClusterView } from "../lib/useCluster";
import { Card, SectionTitle, Tone } from "../components/ui";

function Sparkline({ data, color }: { data: number[]; color: string }) {
  if (data.length < 2) return <div className="h-10" />;
  const min = Math.min(...data);
  const max = Math.max(...data);
  const range = max - min || 1;
  const w = 100;
  const h = 40;
  const pts = data
    .map((v, i) => {
      const x = (i / (data.length - 1)) * w;
      const y = h - ((v - min) / range) * (h - 4) - 2;
      return `${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(" ");
  return (
    <svg viewBox={`0 0 ${w} ${h}`} className="h-10 w-full" preserveAspectRatio="none">
      <polyline points={pts} fill="none" stroke={color} strokeWidth={1.5} vectorEffect="non-scaling-stroke" />
    </svg>
  );
}

const COLORS: Record<Tone, string> = {
  ok: "#30d158",
  warn: "#ffd60a",
  err: "#ff453a",
  leader: "#0a84ff",
  muted: "#8a8f98",
};

function MetricCard({
  label,
  value,
  tone = "muted",
}: {
  label: string;
  value: number;
  tone?: Tone;
}) {
  const [hist, setHist] = useState<number[]>([]);
  const last = useRef<number | null>(null);
  useEffect(() => {
    if (last.current === value && hist.length) return;
    last.current = value;
    setHist((h) => [...h, value].slice(-40));
  }, [value]); // eslint-disable-line

  return (
    <Card hover className="flex flex-col gap-3 p-4">
      <span className="text-[11px] uppercase tracking-wider text-neutral-500">{label}</span>
      <span className="tabular text-3xl font-semibold text-neutral-100">{value}</span>
      <Sparkline data={hist} color={COLORS[tone]} />
    </Card>
  );
}

export function Metrics({ cluster }: { cluster: ClusterView }) {
  const m = cluster.leader?.metrics;
  const num = (s?: string) => (s ? parseInt(s, 10) || 0 : 0);

  return (
    <div className="flex flex-col gap-6">
      <header>
        <h1 className="font-display text-4xl text-neutral-100">Metrics</h1>
        <p className="mt-1 font-mono text-[11px] uppercase tracking-wider text-neutral-500">
          Live · leader Raft state + Replica Repair subsystem
        </p>
      </header>

      {!m ? (
        <Card className="p-8 text-center text-sm text-neutral-600">
          Waiting for a leader to report metrics…
        </Card>
      ) : (
        <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-4">
          <MetricCard label="Commit index" value={num(m.node.commit_index)} tone="leader" />
          <MetricCard label="Applied index" value={num(m.node.applied_index)} tone="leader" />
          <MetricCard label="Term" value={num(m.node.term)} tone="muted" />
          <MetricCard label="Committed blobs" value={m.storage.committed_blobs} tone="ok" />
          <MetricCard label="Blobs healed" value={m.repair.blobs_healed} tone="ok" />
          <MetricCard label="Orphans collected" value={m.repair.orphans_collected} tone="warn" />
          <MetricCard label="Under-replicated" value={m.repair.under_replicated_now}
            tone={m.repair.under_replicated_now > 0 ? "warn" : "ok"} />
          <MetricCard label="Repair passes" value={m.repair.runs} tone="muted" />
        </div>
      )}
    </div>
  );
}
