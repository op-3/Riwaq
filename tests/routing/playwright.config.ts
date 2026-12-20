import { defineConfig } from "@playwright/test";

// Run by scripts/routing-test.sh against the deployed layout it has just started.
const need = (name: string) => process.env[name] ?? (() => { throw new Error(`${name} is not set: run scripts/routing-test.sh`); })();

export default defineConfig({
  testDir: ".",
  outputDir: `../../test-results/routing-${need("RIWAQ_LAYOUT")}`,
  workers: 1,
  timeout: 90_000,
  use: {
    channel: "chrome", viewport: { width: 1440, height: 900 }, locale: "en-GB", timezoneId: "Asia/Riyadh", screenshot: "only-on-failure",
    // The test stack's certificate comes from an authority of its own. Chrome accepts that one key, by its
    // fingerprint; certificate checking stays on for everything else.
    launchOptions: { args: [`--ignore-certificate-errors-spki-list=${need("RIWAQ_SPKI")}`] },
  },
});
