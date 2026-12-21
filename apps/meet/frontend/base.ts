/** Public path with slashes on both ends, "/meet/" or "/". Set RIWAQ_BASE when Meet has its own domain. */
export const base = process.env.RIWAQ_BASE ?? "/meet/";
if (!/^\/([a-z0-9-]+\/)*$/.test(base)) throw new Error("RIWAQ_BASE must start and end with a slash");
