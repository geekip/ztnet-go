import { fileURLToPath, URL } from "node:url";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
const local = (name: string) => fileURLToPath(new URL(name, import.meta.url));
export default defineConfig({
  plugins: [react()],
  resolve: { dedupe: ["@codemirror/state", "@codemirror/view"], alias: {
    "~": local("./src"),
    "next/router": local("./src/compat/router.tsx"),
    "next/link": local("./src/compat/link.tsx"),
    "next/head": local("./src/compat/head.tsx"),
    "next-intl": local("./src/compat/intl.ts"),
    "next-themes": local("./src/compat/theme.tsx"),
  } },
  server: { proxy: { "/api": "http://127.0.0.1:3000" } },
  build: { outDir: "dist", sourcemap: false },
});
