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
