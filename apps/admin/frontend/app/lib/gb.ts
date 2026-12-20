const GB = 1024 ** 3;

/** Storage limits are entered in GB and stored in bytes. Text that is not a number becomes 0, which the server refuses. */
export const toBytes = (text: string) => (text.trim() ? Math.round((Number(text) || 0) * GB) : null);
export const toGb = (bytes: number | null | undefined) => (bytes ? String(Math.round((bytes / GB) * 100) / 100) : "");
