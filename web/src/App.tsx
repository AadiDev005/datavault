import { useEffect, useMemo, useState } from "react";
import { AnimatePresence, motion } from "framer-motion";
import { Page, Sidebar } from "./components/Sidebar";
import { Aurora } from "./components/Aurora";
import { Command, CommandPalette } from "./components/CommandPalette";
import { ToastProvider, useToast } from "./components/Toast";
import { Dot } from "./components/ui";
import { useCluster } from "./lib/useCluster";
import { stepdown } from "./lib/api";
import { clock } from "./lib/format";
import { Overview } from "./pages/Overview";
import { ClusterPage } from "./pages/ClusterPage";
import { Files } from "./pages/Files";
import { Metrics } from "./pages/Metrics";
import { Activity } from "./pages/Activity";

function Console() {
  const [page, setPage] = useState<Page>("overview");
  const [burstKey, setBurstKey] = useState(0);
  const [paletteSignal, setPaletteSignal] = useState(0);
  const [now, setNow] = useState(clock());
  const cluster = useCluster();
  const toast = useToast();
  const bump = () => setBurstKey((k) => k + 1);

  useEffect(() => {
    const t = setInterval(() => setNow(clock()), 1000);
    return () => clearInterval(t);
  }, []);

  const forceFailover = async () => {
    if (!cluster.leaderHTTP) return toast("No leader to step down", "err");
    const ok = await stepdown(cluster.leaderHTTP);
    toast(ok ? "Leadership transfer initiated" : "Transfer failed", ok ? "leader" : "err");
  };

  const commands: Command[] = useMemo(
    () => [
      { id: "go-overview", group: "Go", label: "Overview", hint: "1", run: () => setPage("overview") },
      { id: "go-cluster", group: "Go", label: "Cluster", hint: "2", run: () => setPage("cluster") },
      { id: "go-files", group: "Go", label: "Files", hint: "3", run: () => setPage("files") },
      { id: "go-metrics", group: "Go", label: "Metrics", hint: "4", run: () => setPage("metrics") },
      { id: "go-activity", group: "Go", label: "Activity", hint: "5", run: () => setPage("activity") },
      { id: "act-failover", group: "Action", label: "Force leader failover", run: forceFailover },
      { id: "act-upload", group: "Action", label: "Upload a file", run: () => setPage("files") },
    ],
    [cluster.leaderHTTP],
  );

  return (
    <div className="grain relative flex h-screen w-screen overflow-hidden">
      <Aurora />
      <Sidebar page={page} setPage={setPage} healthy={cluster.healthy} />

      <div className="flex flex-1 flex-col overflow-hidden">
        {/* editorial top bar */}
        <header className="flex items-center justify-between border-b border-white/[0.06] px-8 py-3">
          <div className="flex items-center gap-3 font-mono text-[11px] uppercase tracking-[0.16em] text-neutral-500">
            <Dot tone={cluster.healthy ? "ok" : "err"} pulse={!cluster.healthy} />
            <span className="text-neutral-300">
              {cluster.leader ? `${cluster.leader.cfg.id} leading` : "electing"}
            </span>
            <span className="text-neutral-700">/</span>
            <span>{cluster.nodes.filter((n) => n.up).length}/{cluster.nodes.length} nodes</span>
            <span className="text-neutral-700">/</span>
            <span>quorum {cluster.writeQuorum}</span>
          </div>
          <div className="flex items-center gap-4">
            <span className="tabular font-mono text-[11px] text-neutral-600">{now}</span>
            <button
              onClick={() => setPaletteSignal((s) => s + 1)}
              className="flex items-center gap-2 rounded-lg border border-white/10 bg-white/[0.02] px-2.5 py-1 font-mono text-[11px] text-neutral-400 transition-colors hover:border-white/20 hover:text-neutral-200"
            >
              <span className="rounded bg-white/10 px-1.5 py-0.5 text-[10px]">⌘K</span>
              Commands
            </button>
          </div>
        </header>

        <main className="flex-1 overflow-y-auto">
          <div className="mx-auto max-w-6xl px-8 py-8">
            <AnimatePresence mode="wait">
              <motion.div
                key={page}
                initial={{ opacity: 0, y: 10 }}
                animate={{ opacity: 1, y: 0 }}
                exit={{ opacity: 0, y: -8 }}
                transition={{ duration: 0.22, ease: [0.22, 1, 0.36, 1] }}
              >
                {page === "overview" && <Overview cluster={cluster} burstKey={burstKey} goto={setPage} />}
                {page === "cluster" && <ClusterPage cluster={cluster} burstKey={burstKey} onFailover={forceFailover} />}
                {page === "files" && <Files cluster={cluster} onUploaded={bump} />}
                {page === "metrics" && <Metrics cluster={cluster} />}
                {page === "activity" && <Activity cluster={cluster} />}
              </motion.div>
            </AnimatePresence>
          </div>
        </main>
      </div>

      <CommandPalette commands={commands} openSignal={paletteSignal} />
    </div>
  );
}

export default function App() {
  return (
    <ToastProvider>
      <Console />
    </ToastProvider>
  );
}
