import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import wails from "@wailsio/runtime/plugins/vite";
import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

// pdf.js decodes JPEG 2000 and JBIG2 images (common in scanned PDFs) and ICC
// colour profiles with wasm modules it fetches from the wasmUrl option; without
// them those pages come out blank. The files are served at /pdfjs/wasm/ (dev)
// and copied into the build.
const WASM_DIR = fileURLToPath(new URL("./node_modules/pdfjs-dist/wasm/", import.meta.url));
const WASM_FILES = () => readdirSync(WASM_DIR).filter((f) => /^(jbig2|openjpeg|qcms_bg).*\.wasm$|_nowasm_fallback\.js$/.test(f));
function pdfjsWasm() {
  return {
    name: "pdfjs-wasm",
    configureServer(server: { middlewares: { use: (fn: (req: { url?: string }, res: any, next: () => void) => void) => void } }) {
      server.middlewares.use((req, res, next) => {
        const m = /^\/pdfjs\/wasm\/([\w.]+)$/.exec(req.url ?? "");
        if (!m || !WASM_FILES().includes(m[1])) return next();
        res.setHeader("Content-Type", m[1].endsWith(".wasm") ? "application/wasm" : "text/javascript");
        res.end(readFileSync(WASM_DIR + m[1]));
      });
    },
    generateBundle(this: { emitFile: (f: { type: "asset"; fileName: string; source: Uint8Array }) => void }) {
      for (const f of WASM_FILES()) this.emitFile({ type: "asset", fileName: `pdfjs/wasm/${f}`, source: readFileSync(WASM_DIR + f) });
    },
  };
}

// https://vitejs.dev/config/
export default defineConfig({
  server: {
    host: "127.0.0.1",
    port: Number(process.env.WAILS_VITE_PORT) || 9245,
    strictPort: true,
  },
  plugins: [react(), wails("./bindings"), pdfjsWasm()],
  build: {
    // pdf.js (and its worker) is loaded on demand when the source panel opens
    // a PDF; it is large on purpose and does not slow down the start.
    chunkSizeWarningLimit: 1500,
  },
});
