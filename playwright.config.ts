import { defineConfig } from "@playwright/test";

// Runs against the development stack: start scripts/dev.sh first.
export default defineConfig({
  testDir: "tests/e2e",
  outputDir: "test-results",
  workers: 1, // the tests share one installation
  timeout: 60_000,
  use: { baseURL: "http://localhost:5181/admin/", channel: "chrome", viewport: { width: 1440, height: 900 }, locale: "en-GB", timezoneId: "Asia/Riyadh", screenshot: "only-on-failure", trace: "retain-on-failure" },
  webServer: { command: "npm run dev -w @riwaq/admin-frontend", url: "http://localhost:5181/admin/", reuseExistingServer: true },
});
