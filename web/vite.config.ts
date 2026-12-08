import { defineConfig } from "vite";

// The build output in dist/ is embedded into the Hub binary (web/embed.go).
// During `npm run dev`, API calls are proxied to a Hub on localhost:8080.
export default defineConfig({
  build: { outDir: "dist", emptyOutDir: true },
  server: { proxy: { "/api": "http://localhost:8080" } },
});
