import { useEffect, useState } from "react";
import { useMotionValueEvent, useSpring } from "framer-motion";

// Spring count-up for stat values — small touch that makes numbers feel alive.
export function AnimatedNumber({
  value,
  className,
  format = (n) => n.toLocaleString(),
}: {
  value: number;
  className?: string;
  format?: (n: number) => string;
}) {
  const spring = useSpring(value, { stiffness: 90, damping: 20, mass: 0.6 });
  const [display, setDisplay] = useState(value);

  useEffect(() => {
    spring.set(value);
  }, [value, spring]);

  useMotionValueEvent(spring, "change", (v) => setDisplay(v));

  return <span className={className}>{format(Math.round(display))}</span>;
}
