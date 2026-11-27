import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import wails from "@wailsio/runtime/plugins/vite";

// https://vitejs.dev/config/
export default defineConfig({
  server: {
    host: "127.0.0.1",
    port: Number(process.env.WAILS_VITE_PORT) || 9245,
    strictPort: true,
  },
  plugins: [react(), wails("./bindings")],
  build: {
    // pdf.js (and its worker) is loaded on demand when the source panel opens
    // a PDF; it is large on purpose and does not slow down the start.
    chunkSizeWarningLimit: 1500,
  },
});
