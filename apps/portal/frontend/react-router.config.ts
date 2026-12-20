import type { Config } from "@react-router/dev/config";

// A static single-page build at the root of its address. Portal's own server serves it; there is no Node server.
export default { ssr: false, basename: "/" } satisfies Config;
