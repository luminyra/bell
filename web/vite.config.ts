import path from "node:path";

import { lookFirst } from "@luminyra/console/vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { defineConfig } from "vite";

// The console is a static site in dist/, deployed apart from bell.
// `pnpm dev` passes bell's API on to the bell at
// BELL_SERVER, and reads public/config.json, which is not in git.
const server = process.env.BELL_SERVER ?? "http://127.0.0.1:8080";

export default defineConfig({
  base: "./",
  plugins: [react(), tailwindcss(), lookFirst()],
  resolve: {
    alias: { "@": path.resolve(import.meta.dirname, "src") },
  },
  // The dev server serves @luminyra/console as source, one copy of it, and
  // bundles what that imports, which it does not look for in a package.
  optimizeDeps: {
    exclude: ["@luminyra/console"],
    include: ["@base-ui/react/*", "@tanstack/react-table", "class-variance-authority", "cmdk", "i18next-browser-languagedetector", "motion/react", "react-dom/client", "recharts"],
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    assetsDir: "assets",
  },
  server: {
    proxy: {
      "/v1": server,
    },
  },
});
