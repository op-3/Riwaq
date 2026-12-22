import base from "../install/playwright.config";

// Run by scripts/upgrade-test.sh on the disposable server it installed the published version on.
export default { ...base, testDir: ".", outputDir: "../../test-results/upgrade", timeout: 25 * 60_000 };
