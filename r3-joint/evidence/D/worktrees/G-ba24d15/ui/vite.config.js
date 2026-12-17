import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import productSources from "./src/product-sources.mjs";

export default defineConfig({
  // Embed just the relevant source keys. Locale files remain lazy-loaded.
  define: { "import.meta.productSources": JSON.stringify(productSources) },
  plugins: [react()],
  base: "/",
  build: {
    outDir: "../internal/workbench/web",
    emptyOutDir: true,
    rolldownOptions: { input: { desktop: "index.html", mobile: "mobile.html" } },
  },
  server: { proxy: { "/api": { target: "http://localhost:17777", ws: true } } },
});
