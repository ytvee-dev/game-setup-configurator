import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { defineConfig, loadEnv } from "vite";

export default defineConfig(({ mode }) => {
  const { VITE_API_PROXY_TARGET } = loadEnv(mode, process.cwd(), "VITE_API_PROXY_TARGET");

  return {
    plugins: [react(), tailwindcss()],
    server: {
      host: "127.0.0.1",
      port: 5173,
      strictPort: true,
      proxy: {
        "/api": {
          target: VITE_API_PROXY_TARGET || "http://127.0.0.1:8090",
          // Keep the browser-facing Host for the backend's Origin check.
          changeOrigin: false,
        },
      },
    },
  };
});
