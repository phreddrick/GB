import { defineConfig } from "vite";

export default defineConfig({
  build: { rollupOptions: { input: ["racegen/index.html", "game/index.html", "game/home/index.html"] } },
});
