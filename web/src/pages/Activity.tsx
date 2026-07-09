import { AnimatePresence, motion } from "framer-motion";
import { ClusterEvent, ClusterView } from "../lib/useCluster";
import { Card, Dot, Tone } from "../components/ui";

const tone = (k: ClusterEvent["kind"]): Tone =>
  k === "node-down" ? "err" : k === "election" ? "leader" : k === "upload" ? "ok" : k === "repair" ? "warn" : "muted";

const label = (k: ClusterEvent["kind"]) =>
  ({ election: "ELECTION", "node-down": "OFFLINE", "node-up": "REJOIN", upload: "COMMIT", repair: "REPAIR", info: "INFO" })[k];

export function Activity({ cluster }: { cluster: ClusterView }) {
  return (
    <div className="flex flex-col gap-6">
      <header>
        <h1 className="font-display text-4xl text-neutral-100">Activity</h1>
        <p className="mt-1 font-mono text-[11px] uppercase tracking-wider text-neutral-500">
          Newest first · elections · uploads · failures · rejoins
        </p>
      </header>

      <Card className="p-2">
        {cluster.events.length === 0 ? (
          <div className="px-4 py-12 text-center text-sm text-neutral-600">
            Watching the cluster… try uploading a file or forcing a failover.
          </div>
        ) : (
          <ul className="relative flex flex-col">
            {/* timeline rail */}
            <div className="absolute bottom-3 left-[27px] top-3 w-px bg-ink-700/70" />
            <AnimatePresence initial={false}>
              {cluster.events.map((e) => (
                <motion.li
                  key={e.id}
                  layout
                  initial={{ opacity: 0, x: -12 }}
                  animate={{ opacity: 1, x: 0 }}
                  exit={{ opacity: 0 }}
                  transition={{ type: "spring", stiffness: 500, damping: 40 }}
                  className="relative flex items-center gap-4 rounded-xl px-3 py-2.5 hover:bg-ink-800/40"
                >
                  <span className="z-10 flex h-6 w-6 items-center justify-center rounded-full border border-ink-700 bg-ink-900">
                    <Dot tone={tone(e.kind)} />
                  </span>
                  <span className="w-16 shrink-0 text-[10px] font-medium tracking-wider text-neutral-500">
                    {label(e.kind)}
                  </span>
                  <span className="flex-1 text-sm text-neutral-200">{e.text}</span>
                  <span className="tabular text-[11px] text-neutral-600">{e.at}</span>
                </motion.li>
              ))}
            </AnimatePresence>
          </ul>
        )}
      </Card>
    </div>
  );
}
