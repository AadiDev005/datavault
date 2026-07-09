import { AnimatePresence, motion } from "framer-motion";
import { NodeView } from "../lib/useCluster";

// Fixed on-canvas positions per node (by index) so nodes never jump — only the
// crown and the leader halo move when leadership changes.
const POS = [
  { x: 165, y: 155 },
  { x: 455, y: 155 },
  { x: 310, y: 350 },
];
const W = 620;
const H = 470;

function stroke(state: NodeView["state"]): string {
  switch (state) {
    case "Leader":
      return "#0a84ff";
    case "Follower":
      return "#30d158";
    case "Candidate":
      return "#ffd60a";
    default:
      return "#ff453a";
  }
}

function Packet({
  from,
  to,
  delay,
  duration,
  color,
  size = 3,
  repeat = true,
}: {
  from: { x: number; y: number };
  to: { x: number; y: number };
  delay: number;
  duration: number;
  color: string;
  size?: number;
  repeat?: boolean;
}) {
  return (
    <motion.circle
      r={size}
      fill={color}
      initial={{ cx: from.x, cy: from.y, opacity: 0 }}
      animate={{ cx: [from.x, to.x], cy: [from.y, to.y], opacity: [0, 1, 1, 0] }}
      transition={{ duration, delay, ease: "easeInOut", repeat: repeat ? Infinity : 0, repeatDelay: 0.5 }}
    />
  );
}

function Crown({ x, y }: { x: number; y: number }) {
  return (
    <motion.g
      initial={false}
      animate={{ x, y }}
      transition={{ type: "spring", stiffness: 240, damping: 24 }}
    >
      <path
        d="M -12 3 L -12 -6 L -5 0 L 0 -9 L 5 0 L 12 -6 L 12 3 Z"
        fill="#0a84ff"
        stroke="#bcdcff"
        strokeWidth={0.75}
        strokeLinejoin="round"
      />
    </motion.g>
  );
}

export function Topology({ nodes, burstKey }: { nodes: NodeView[]; burstKey: number }) {
  const leaderIdx = nodes.findIndex((n) => n.state === "Leader");
  const leaderPos = leaderIdx >= 0 ? POS[leaderIdx] : null;

  return (
    <div className="relative overflow-hidden rounded-2xl border border-white/[0.06] bg-black">
      <div className="grid-field absolute inset-0 opacity-60" />
      <div className="absolute left-4 top-3 font-mono text-[10px] uppercase tracking-[0.18em] text-neutral-600">
        cluster · raft
      </div>
      <svg viewBox={`0 0 ${W} ${H}`} className="relative w-full">
        <defs>
          <filter id="soft" x="-60%" y="-60%" width="220%" height="220%">
            <feGaussianBlur stdDeviation="7" />
          </filter>
          <radialGradient id="node-fill" cx="35%" cy="30%" r="80%">
            <stop offset="0%" stopColor="#1a1c22" />
            <stop offset="100%" stopColor="#0a0a0c" />
          </radialGradient>
          <linearGradient id="edge" x1="0" y1="0" x2="1" y2="0">
            <stop offset="0%" stopColor="#0a84ff" stopOpacity="0.05" />
            <stop offset="100%" stopColor="#0a84ff" stopOpacity="0.5" />
          </linearGradient>
        </defs>

        {/* faint full-mesh edges */}
        {nodes.map((_, i) =>
          nodes.slice(i + 1).map((_, j) => {
            const a = POS[i];
            const b = POS[i + 1 + j];
            return (
              <line key={`m-${i}-${j}`} x1={a.x} y1={a.y} x2={b.x} y2={b.y}
                stroke="#ffffff" strokeOpacity={0.05} strokeWidth={1} />
            );
          }),
        )}

        {/* active replication edges: flowing dashes + packets */}
        {leaderPos &&
          nodes.map((n, i) => {
            if (i === leaderIdx || !n.up) return null;
            const f = POS[i];
            return (
              <g key={`edge-${i}`}>
                <motion.line
                  x1={leaderPos.x} y1={leaderPos.y} x2={f.x} y2={f.y}
                  stroke="url(#edge)" strokeWidth={1.5} strokeDasharray="3 7"
                  animate={{ strokeDashoffset: [0, -20] }}
                  transition={{ duration: 1.1, repeat: Infinity, ease: "linear" }}
                />
                <Packet from={leaderPos} to={f} delay={i * 0.2} duration={1.7} color="#4c9bff" />
                <g key={`burst-${burstKey}-${i}`}>
                  <Packet from={leaderPos} to={f} delay={0} duration={0.65} color="#a9d6ff" size={4.5} repeat={false} />
                  <Packet from={leaderPos} to={f} delay={0.16} duration={0.65} color="#a9d6ff" size={4} repeat={false} />
                  <Packet from={leaderPos} to={f} delay={0.32} duration={0.65} color="#a9d6ff" size={3.5} repeat={false} />
                </g>
              </g>
            );
          })}

        {/* nodes */}
        {nodes.map((n, i) => {
          const p = POS[i];
          const c = stroke(n.state);
          const isLeader = n.state === "Leader";
          return (
            <g key={n.cfg.id} opacity={n.up ? 1 : 0.4}>
              {/* leader consensus halo */}
              {isLeader && (
                <motion.circle
                  cx={p.x} cy={p.y} r={46} fill="none" stroke={c} strokeWidth={1}
                  strokeDasharray="2 6"
                  animate={{ rotate: 360 }}
                  transition={{ duration: 14, repeat: Infinity, ease: "linear" }}
                  style={{ transformOrigin: `${p.x}px ${p.y}px` }}
                />
              )}
              {n.up && <circle cx={p.x} cy={p.y} r={40} fill={c} opacity={0.14} filter="url(#soft)" />}
              <circle cx={p.x} cy={p.y} r={38} fill="url(#node-fill)" stroke={c} strokeWidth={1.5} />
              {/* glossy top highlight */}
              <ellipse cx={p.x} cy={p.y - 14} rx={22} ry={10} fill="#ffffff" opacity={n.up ? 0.06 : 0} />
              <text x={p.x} y={p.y - 1} textAnchor="middle" fill="#f5f5f7" fontSize={13} fontWeight={600}>
                {n.cfg.id}
              </text>
              <text x={p.x} y={p.y + 15} textAnchor="middle" fontSize={9}
                fill={n.up ? c : "#ff453a"} style={{ letterSpacing: 1, fontFamily: "JetBrains Mono, monospace" }}>
                {n.state.toUpperCase()}
              </text>
              {!n.up && (
                <text x={p.x} y={p.y + 60} textAnchor="middle" fontSize={9} fill="#ff453a"
                  style={{ fontFamily: "JetBrains Mono, monospace", letterSpacing: 1 }}>
                  OFFLINE
                </text>
              )}
            </g>
          );
        })}

        <AnimatePresence>
          {leaderPos && <Crown key="crown" x={leaderPos.x} y={leaderPos.y - 60} />}
        </AnimatePresence>
      </svg>
    </div>
  );
}
