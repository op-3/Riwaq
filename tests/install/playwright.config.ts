import { defineConfig } from "@playwright/test";

// Run by scripts/install-test.sh against the disposable server it has just installed.
const need = (name: string) => process.env[name] ?? (() => { throw new Error(`${name} is not set: run scripts/install-test.sh`); })();

export default defineConfig({
  testDir: ".",
  outputDir: "../../test-results/install",
  workers: 1,
  timeout: 15 * 60_000,
  use: {
    channel: "chrome", actionTimeout: 60_000, navigationTimeout: 60_000, viewport: { width: 1440, height: 900 }, locale: "en-GB", timezoneId: "Asia/Riyadh", screenshot: "only-on-failure", trace: "retain-on-failure",
    // Two keys are accepted, by fingerprint: the setup certificate Caddy made for the server's address, and the
    // organization's own certificate uploaded in the wizard. Certificate checking stays on for everything else.
    launchOptions: { args: [`--ignore-certificate-errors-spki-list=${need("RIWAQ_SETUP_SPKI")},${need("RIWAQ_SITE_SPKI")}${process.env.RIWAQ_NODE_SPKI ? `,${process.env.RIWAQ_NODE_SPKI}` : ""}`,
      `--host-resolver-rules=MAP riwaq.localhost ${need("RIWAQ_TEST_BIND")},MAP *.riwaq.localhost ${need("RIWAQ_TEST_BIND")}${process.env.RIWAQ_NODE_BIND ? `,MAP media-1.riwaq.test ${process.env.RIWAQ_NODE_BIND}` : ""}`, "--use-fake-device-for-media-stream", "--use-fake-ui-for-media-stream"] },
  },
});
