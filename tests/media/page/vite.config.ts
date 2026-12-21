import { defineConfig } from "vite";

// The harness page, built into dist/ and served by mediabench.
export default defineConfig({ root: __dirname, base: "./", build: { outDir: "dist", emptyOutDir: true, target: "es2022" } });
