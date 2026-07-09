import { motion } from "framer-motion";

// Slow-drifting blurred color fields behind everything — ambient depth, used
// sparingly (low opacity) so content stays the focus.
export function Aurora() {
  return (
    <div className="pointer-events-none fixed inset-0 -z-10 overflow-hidden">
      <motion.div
        className="absolute -left-40 -top-40 h-[38rem] w-[38rem] rounded-full blur-[130px]"
        style={{ background: "radial-gradient(circle, rgba(10,132,255,0.12), transparent 62%)" }}
        animate={{ x: [0, 80, -20, 0], y: [0, 40, 80, 0] }}
        transition={{ duration: 28, repeat: Infinity, ease: "easeInOut" }}
      />
      <motion.div
        className="absolute right-[-10rem] top-24 h-[34rem] w-[34rem] rounded-full blur-[130px]"
        style={{ background: "radial-gradient(circle, rgba(120,80,255,0.09), transparent 62%)" }}
        animate={{ x: [0, -60, 30, 0], y: [0, 60, -30, 0] }}
        transition={{ duration: 34, repeat: Infinity, ease: "easeInOut" }}
      />
    </div>
  );
}
