import { fileURLToPath } from "node:url";
import { defineConfig } from "vitest/config";

export default defineConfig({
  build: {
    lib: { entry: "frontend/index.tsx", formats: ["es"], fileName: "index", cssFileName: "index" },
    rollupOptions: { external: ["react", "react/jsx-runtime", "@wailscord/api", "@wailscord/api/icons"] },
  },
  test: { alias: { "@wailscord/api": fileURLToPath(new URL("./frontend/testing/api.ts", import.meta.url)) } },
});
