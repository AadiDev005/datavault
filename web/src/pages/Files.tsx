import { useRef, useState } from "react";
import { AnimatePresence, motion } from "framer-motion";
import { ClusterView } from "../lib/useCluster";
import { Badge, Card, SectionTitle } from "../components/ui";
import { bytes, shortHash } from "../lib/format";
import { deleteFile, downloadURL, uploadFile } from "../lib/api";

const PHASES = ["Hashing", "Streaming", "Replicating", "Consensus", "Committed"];

interface UploadState {
  name: string;
  phase: number;
  error?: string;
  done?: boolean;
}

export function Files({ cluster, onUploaded }: { cluster: ClusterView; onUploaded: () => void }) {
  const { files, leader, leaderHTTP, nodes } = cluster;
  const [upload, setUpload] = useState<UploadState | null>(null);
  const [dragging, setDragging] = useState(false);
  const [openKey, setOpenKey] = useState<string | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  const serveBase = leader?.cfg.base ?? nodes.find((n) => n.up)?.cfg.base ?? "";

  const doUpload = async (file: File) => {
    if (!leaderHTTP) {
      setUpload({ name: file.name, phase: 0, error: "No leader available" });
      setTimeout(() => setUpload(null), 3500);
      return;
    }
    setUpload({ name: file.name, phase: 0 });
    // Illustrate the write-path stages while the real PUT is in flight; the
    // final "Committed" is gated on the server's actual response.
    let step = 0;
    const timer = setInterval(() => {
      step = Math.min(step + 1, 3);
      setUpload((u) => (u ? { ...u, phase: step } : u));
    }, 420);

    const res = await uploadFile(leaderHTTP, file.name, file);
    clearInterval(timer);
    if (res.ok) {
      setUpload({ name: file.name, phase: 4, done: true });
      onUploaded();
      cluster.refresh();
      setTimeout(() => setUpload(null), 2400);
    } else {
      setUpload({ name: file.name, phase: step, error: res.message || "upload failed" });
      setTimeout(() => setUpload(null), 4500);
    }
  };

  const onDrop = (e: React.DragEvent) => {
    e.preventDefault();
    setDragging(false);
    const f = e.dataTransfer.files?.[0];
    if (f) doUpload(f);
  };

  const remove = async (key: string) => {
    if (!leaderHTTP) return;
    await deleteFile(leaderHTTP, key);
    cluster.refresh();
  };

  return (
    <div className="flex flex-col gap-6">
      <header>
        <h1 className="font-display text-4xl text-neutral-100">Files</h1>
        <p className="mt-1 font-mono text-[11px] uppercase tracking-wider text-neutral-500">
          Content-addressed · replicated to a write quorum before commit
        </p>
      </header>

      {/* Drag-and-drop upload surface */}
      <div
        onDragOver={(e) => {
          e.preventDefault();
          setDragging(true);
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={onDrop}
        onClick={() => inputRef.current?.click()}
        className={`relative cursor-pointer overflow-hidden rounded-2xl border border-dashed p-8 text-center transition-colors ${
          dragging ? "border-state-leader bg-state-leader/5" : "border-ink-600 bg-ink-900/40"
        }`}
      >
        <input
          ref={inputRef}
          type="file"
          className="hidden"
          onChange={(e) => {
            const f = e.target.files?.[0];
            if (f) doUpload(f);
            e.target.value = "";
          }}
        />
        <AnimatePresence mode="wait">
          {upload ? (
            <motion.div
              key="pipeline"
              initial={{ opacity: 0 }}
              animate={{ opacity: 1 }}
              exit={{ opacity: 0 }}
              className="flex flex-col items-center gap-4"
            >
              <div className="text-sm text-neutral-300">
                {upload.error ? "Upload failed" : upload.done ? "Committed" : "Uploading"}{" "}
                <span className="text-neutral-500">· {upload.name}</span>
              </div>
              <div className="flex items-center gap-2">
                {PHASES.map((p, i) => {
                  const active = i <= upload.phase && !upload.error;
                  const current = i === upload.phase && !upload.done && !upload.error;
                  return (
                    <div key={p} className="flex items-center gap-2">
                      <div className="flex flex-col items-center gap-1.5">
                        <motion.span
                          animate={{
                            scale: current ? [1, 1.35, 1] : 1,
                            opacity: active ? 1 : 0.3,
                          }}
                          transition={{ duration: 0.8, repeat: current ? Infinity : 0 }}
                          className={`h-2.5 w-2.5 rounded-full ${
                            upload.error && i === upload.phase
                              ? "bg-state-err"
                              : active
                                ? "bg-state-leader"
                                : "bg-ink-600"
                          }`}
                        />
                        <span
                          className={`text-[10px] ${active ? "text-neutral-300" : "text-neutral-600"}`}
                        >
                          {p}
                        </span>
                      </div>
                      {i < PHASES.length - 1 && (
                        <div
                          className={`mb-4 h-px w-8 ${i < upload.phase ? "bg-state-leader/60" : "bg-ink-600"}`}
                        />
                      )}
                    </div>
                  );
                })}
              </div>
              {upload.error && <div className="text-xs text-state-err">{upload.error}</div>}
            </motion.div>
          ) : (
            <motion.div key="prompt" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }}>
              <div className="text-sm text-neutral-300">Drop a file, or click to upload</div>
              <div className="mt-1 text-xs text-neutral-600">
                Streamed to the leader → replicated → committed via Raft
              </div>
            </motion.div>
          )}
        </AnimatePresence>
      </div>

      <div>
        <SectionTitle right={<span className="text-xs text-neutral-600">{files.length} files</span>}>
          Browser
        </SectionTitle>
        <Card className="divide-y divide-ink-800/80">
          {files.length === 0 && (
            <div className="px-4 py-10 text-center text-sm text-neutral-600">No files yet.</div>
          )}
          {files.map((f) => {
            const open = openKey === f.key;
            return (
              <div key={f.key}>
                <button
                  onClick={() => setOpenKey(open ? null : f.key)}
                  className="flex w-full items-center gap-4 px-4 py-3 text-left transition-colors hover:bg-ink-800/40"
                >
                  <span className="text-neutral-500">▤</span>
                  <span className="flex-1 truncate text-sm text-neutral-100">{f.key}</span>
                  <Badge tone="muted">v{f.version}</Badge>
                  <Badge tone={f.under_replicated ? "warn" : "ok"}>
                    {f.replica_count}/{f.desired_rf} replicas
                  </Badge>
                  <span className="tabular w-20 text-right text-xs text-neutral-500">
                    {bytes(f.size)}
                  </span>
                </button>
                <AnimatePresence>
                  {open && (
                    <motion.div
                      initial={{ height: 0, opacity: 0 }}
                      animate={{ height: "auto", opacity: 1 }}
                      exit={{ height: 0, opacity: 0 }}
                      className="overflow-hidden bg-ink-900/40"
                    >
                      <div className="grid grid-cols-2 gap-x-8 gap-y-2 px-4 py-4 text-xs">
                        <Field label="Content hash" value={<span className="tabular">{shortHash(f.hash)}…</span>} />
                        <Field label="Version" value={f.version} />
                        <Field
                          label="Commit replicas"
                          value={f.commit_replicas?.join(", ") || "—"}
                          hint="durable at commit time (immutable)"
                        />
                        <Field
                          label="Live replicas"
                          value={f.live_replicas?.join(", ") || "—"}
                          hint="who holds it now (refreshed)"
                        />
                      </div>
                      <div className="flex gap-2 px-4 pb-4">
                        <a
                          href={serveBase ? downloadURL(serveBase, f.key) : "#"}
                          className="rounded-lg border border-ink-600 bg-ink-800/60 px-3 py-1.5 text-xs text-neutral-200 hover:bg-ink-700"
                        >
                          Download
                        </a>
                        <button
                          onClick={() => remove(f.key)}
                          className="rounded-lg border border-state-err/40 bg-state-err/10 px-3 py-1.5 text-xs text-state-err hover:bg-state-err/20"
                        >
                          Delete
                        </button>
                      </div>
                    </motion.div>
                  )}
                </AnimatePresence>
              </div>
            );
          })}
        </Card>
      </div>
    </div>
  );
}

function Field({ label, value, hint }: { label: string; value: React.ReactNode; hint?: string }) {
  return (
    <div className="flex flex-col gap-0.5">
      <span className="text-neutral-500">{label}</span>
      <span className="text-neutral-200">{value}</span>
      {hint && <span className="text-[10px] text-neutral-600">{hint}</span>}
    </div>
  );
}
