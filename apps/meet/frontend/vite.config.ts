import { reactRouter } from "@react-router/dev/vite";
import tailwindcss from "@tailwindcss/vite";
import { defineConfig } from "vite";
import { base } from "./base.ts";

const backend = { target: process.env.RIWAQ_BACKEND ?? "http://127.0.0.1:8086", rewrite: (p: string) => p.slice(base.length - 1), ws: true };

export default defineConfig({
  base,
  plugins: [tailwindcss(), reactRouter()],
  resolve: { tsconfigPaths: true },
  server: { port: 5184, strictPort: true, proxy: { [`${base}api`]: backend, [`${base}auth`]: backend } },
});
