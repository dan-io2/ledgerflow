import type { Config } from "tailwindcss";
export default {
  content: ["./app/**/*.{ts,tsx}", "./components/**/*.{ts,tsx}"],
  theme: { extend: { colors: { ink: "#0a1220", panel: "#111d2e", line: "#24324a", mint: "#48d7b0", coral: "#ff806b" }, boxShadow: { panel: "0 18px 45px rgba(0,0,0,.22)" } } },
  plugins: [],
} satisfies Config;
