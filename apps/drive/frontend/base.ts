/** Public path with slashes on both ends, "/drive/" or "/". Set RIWAQ_BASE when Drive has its own domain. */
export const base = process.env.RIWAQ_BASE ?? "/drive/";
if (!/^\/([a-z0-9-]+\/)*$/.test(base)) throw new Error("RIWAQ_BASE must start and end with a slash");
