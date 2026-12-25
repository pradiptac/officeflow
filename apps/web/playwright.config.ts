import { defineConfig } from "@playwright/test";

// Needs the running stack (make dev). Start with: make e2e
const executablePath = process.env.CHROMIUM_PATH;

export default defineConfig({
  testDir: "e2e",
  outputDir: "../../.build/e2e",
  timeout: 60_000,
  workers: 1,
  reporter: "list",
  use: {
    ...(executablePath ? { launchOptions: { executablePath } } : { channel: "chrome" }),
    actionTimeout: 10_000,
    screenshot: "only-on-failure",
  },
});
