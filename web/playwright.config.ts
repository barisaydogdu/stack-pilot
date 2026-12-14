import { defineConfig } from "@playwright/test";
import { existsSync } from "node:fs";

export default defineConfig({
  testDir: "e2e",
  workers: 1,
  timeout: 60000,
  use: {
    baseURL: "http://127.0.0.1:5173",
    channel: existsSync("/usr/bin/google-chrome") ? "chrome" : undefined,
    trace: "retain-on-failure",
  },
  webServer: {
    command: "bash ../scripts/e2e.sh",
    url: "http://127.0.0.1:5173/api/v1/health",
    reuseExistingServer: false,
    gracefulShutdown: { signal: "SIGTERM", timeout: 7000 },
  },
});
