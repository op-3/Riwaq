import type { Config } from "@react-router/dev/config";
import { base } from "./base.ts";

// A static single-page build. Admin's own server serves it, there is no Node server in production.
export default { ssr: false, basename: base } satisfies Config;
