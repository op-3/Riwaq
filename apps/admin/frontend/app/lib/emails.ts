/** Splits pasted text into addresses. Understands lists from mail programs: `Dana Khoury <dana@x.example>; huda@x.example`. */
export function readEmails(text: string): string[] {
  const parts = text.split(/[\s,;،؛]+/).map((p) => p.replace(/^[<("']+|[>)"']+$/g, "").toLowerCase()).filter(Boolean);
  // When the text has addresses, words without "@" are names. Otherwise keep them, so a mistake is visible.
  const addresses = parts.filter((p) => p.includes("@"));
  return [...new Set(addresses.length ? addresses : parts)];
}

/** The server checks again. This only marks mistakes early. */
export const isEmail = (s: string) => /^[^\s@]+@[^\s@]+\.[^\s@.]+$/.test(s);
