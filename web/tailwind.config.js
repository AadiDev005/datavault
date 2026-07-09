/** @type {import('tailwindcss').Config} */
export default {
  content: ["./index.html", "./src/**/*.{ts,tsx}"],
  theme: {
    extend: {
      colors: {
        // Near-black surfaces, restrained grays. Color is reserved for state.
        ink: {
          950: "#050506",
          900: "#0a0a0c",
          850: "#0e0f12",
          800: "#141519",
          700: "#1c1e24",
          600: "#282b33",
        },
        state: {
          ok: "#30d158",
          warn: "#ffd60a",
          err: "#ff453a",
          leader: "#0a84ff",
        },
      },
      fontFamily: {
        sans: [
          "Inter", "-apple-system", "BlinkMacSystemFont", "SF Pro Text",
          "Segoe UI", "Roboto", "system-ui", "sans-serif",
        ],
        display: ["Instrument Serif", "ui-serif", "Georgia", "serif"],
        mono: ["JetBrains Mono", "SF Mono", "ui-monospace", "Menlo", "monospace"],
      },
      boxShadow: {
        lift: "0 1px 0 0 rgba(255,255,255,0.04) inset, 0 8px 30px -12px rgba(0,0,0,0.6)",
        glow: "0 0 0 1px rgba(10,132,255,0.4), 0 0 28px -4px rgba(10,132,255,0.55)",
      },
    },
  },
  plugins: [],
};
