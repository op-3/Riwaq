import { reactRouter } from "@react-router/dev/vite";
import tailwindcss from "@tailwindcss/vite";
import { defineConfig } from "vite";

const backend = { target: process.env.RIWAQ_BACKEND ?? "http://127.0.0.1:8083" };

export default defineConfig({
  base: "/",
  plugins: [tailwindcss(), reactRouter()],
  resolve: { tsconfigPaths: true },
  server: { port: 5182, strictPort: true, proxy: { "/api": backend, "/auth": backend } },
});
