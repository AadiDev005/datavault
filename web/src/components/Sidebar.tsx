import { motion } from "framer-motion";
import { Dot } from "./ui";

export type Page = "overview" | "files" | "cluster" | "metrics" | "activity";

const ITEMS: { id: Page; label: string; num: string }[] = [
  { id: "overview", label: "Overview", num: "01" },
  { id: "cluster", label: "Cluster", num: "02" },
  { id: "files", label: "Files", num: "03" },
  { id: "metrics", label: "Metrics", num: "04" },
  { id: "activity", label: "Activity", num: "05" },
];

export function Sidebar({
  page,
  setPage,
  healthy,
}: {
  page: Page;
  setPage: (p: Page) => void;
  healthy: boolean;
}) {
  return (
    <aside className="flex w-64 shrink-0 flex-col border-r border-white/[0.06] bg-black/30 px-4 py-6 backdrop-blur-xl">
      <div className="flex items-center gap-3 px-2 pb-8">
        <div className="flex h-9 w-9 items-center justify-center rounded-lg border border-white/10 bg-white/[0.03] font-display text-lg text-neutral-100">
          D
        </div>
        <div className="leading-tight">
          <div className="text-[15px] font-semibold tracking-tight text-neutral-100">DataVault</div>
          <div className="font-mono text-[9px] uppercase tracking-[0.22em] text-neutral-600">
            ops console
          </div>
        </div>
      </div>

      <nav className="flex flex-col gap-0.5">
        {ITEMS.map((it) => {
          const active = page === it.id;
          return (
            <button
              key={it.id}
              onClick={() => setPage(it.id)}
              className="group relative flex items-center gap-3 rounded-lg px-3 py-2.5 text-left"
            >
              {active && (
                <motion.span
                  layoutId="nav-active"
                  className="absolute inset-0 rounded-lg border border-white/10 bg-white/[0.04]"
                  transition={{ type: "spring", stiffness: 500, damping: 40 }}
                />
              )}
              <span
                className={`relative font-mono text-[10px] ${active ? "text-state-leader" : "text-neutral-700"}`}
              >
                {it.num}
              </span>
              <span
                className={`relative text-sm transition-colors ${
                  active ? "text-neutral-100" : "text-neutral-500 group-hover:text-neutral-300"
                }`}
              >
                {it.label}
              </span>
            </button>
          );
        })}
      </nav>

      <div className="mt-auto flex flex-col gap-3">
        <div className="flex items-center gap-2 rounded-lg border border-white/[0.06] bg-white/[0.02] px-3 py-2.5">
          <Dot tone={healthy ? "ok" : "err"} pulse={!healthy} />
          <span className="font-mono text-[10px] uppercase tracking-wider text-neutral-400">
            {healthy ? "healthy" : "degraded"}
          </span>
        </div>
        <div className="px-2 font-mono text-[9px] uppercase tracking-[0.18em] text-neutral-700">
          raft · no database
        </div>
      </div>
    </aside>
  );
}
