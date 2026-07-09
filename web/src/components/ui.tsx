import { motion } from "framer-motion";
import { ReactNode } from "react";

export type Tone = "ok" | "warn" | "err" | "leader" | "muted";

const toneText: Record<Tone, string> = {
  ok: "text-state-ok",
  warn: "text-state-warn",
  err: "text-state-err",
  leader: "text-state-leader",
  muted: "text-neutral-400",
};
const toneBg: Record<Tone, string> = {
  ok: "bg-state-ok",
  warn: "bg-state-warn",
  err: "bg-state-err",
  leader: "bg-state-leader",
  muted: "bg-neutral-500",
};

export function Dot({ tone, pulse }: { tone: Tone; pulse?: boolean }) {
  return (
    <span className="relative inline-flex h-2 w-2">
      {pulse && (
        <span className={`absolute inline-flex h-full w-full rounded-full opacity-60 ${toneBg[tone]} animate-ping`} />
      )}
      <span className={`relative inline-flex h-2 w-2 rounded-full ${toneBg[tone]}`} />
    </span>
  );
}

// Editorial chip — squared, hairline border, monospace (Goodflix-style tags).
export function Badge({ tone = "muted", children }: { tone?: Tone; children: ReactNode }) {
  return (
    <span
      className={`inline-flex items-center gap-1.5 rounded-md border border-white/10 bg-white/[0.02] px-2 py-0.5 font-mono text-[10px] uppercase tracking-wider tabular ${toneText[tone]}`}
    >
      {children}
    </span>
  );
}

export function Card({
  children,
  className = "",
  hover = false,
}: {
  children: ReactNode;
  className?: string;
  hover?: boolean;
}) {
  return (
    <motion.div
      whileHover={hover ? { y: -3 } : undefined}
      transition={{ type: "spring", stiffness: 400, damping: 28 }}
      className={`group relative rounded-2xl border border-ink-700/60 bg-ink-850/50 shadow-lift backdrop-blur-xl ${
        hover ? "hover:border-ink-600/80" : ""
      } ${className}`}
    >
      {hover && (
        <div className="pointer-events-none absolute inset-0 rounded-2xl opacity-0 transition-opacity duration-300 group-hover:opacity-100"
          style={{ boxShadow: "inset 0 1px 0 0 rgba(255,255,255,0.06)" }} />
      )}
      {children}
    </motion.div>
  );
}

export function Stat({
  label,
  value,
  sub,
  tone = "muted",
}: {
  label: string;
  value: ReactNode;
  sub?: ReactNode;
  tone?: Tone;
}) {
  return (
    <div className="flex flex-col gap-2 p-5">
      <span className="font-mono text-[10px] uppercase tracking-[0.16em] text-neutral-500">{label}</span>
      <span className={`text-[28px] font-semibold leading-none tabular ${toneText[tone]}`}>{value}</span>
      {sub && <span className="font-mono text-[11px] text-neutral-500">{sub}</span>}
    </div>
  );
}

export function SectionTitle({ children, right }: { children: ReactNode; right?: ReactNode }) {
  return (
    <div className="mb-4 flex items-center justify-between">
      <h2 className="font-mono text-[10px] font-medium uppercase tracking-[0.18em] text-neutral-500">{children}</h2>
      {right}
    </div>
  );
}

// Staggered entrance reveal.
export function Reveal({
  children,
  delay = 0,
  className = "",
}: {
  children: ReactNode;
  delay?: number;
  className?: string;
}) {
  return (
    <motion.div
      initial={{ opacity: 0, y: 12 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ duration: 0.5, delay, ease: [0.22, 1, 0.36, 1] }}
      className={className}
    >
      {children}
    </motion.div>
  );
}
