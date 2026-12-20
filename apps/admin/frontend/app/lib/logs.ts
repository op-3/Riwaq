import type { LogLine } from "./api";

export type Level = "error" | "warn" | "info" | "debug";
/** A line as the Logs page shows it. `level` is only what the line itself says; nothing is guessed from the stream. */
export type Entry = { at: string; service: string; level: Level | null; message: string; text: string };

const LEVELS: Record<string, Level> = {
  error: "error", err: "error", fatal: "error", panic: "error", critical: "error", crit: "error", severe: "error",
  warn: "warn", warning: "warn",
  info: "info", notice: "info", log: "info",
  debug: "debug", trace: "debug",
};

// Plain-text formats: Keycloak's "2026-12-20 09:41:06,871 ERROR [...]", PostgreSQL's "ERROR:  …", Valkey's "# " and "* ".
const WORD = /(?:^|[\s[])(ERROR|FATAL|PANIC|SEVERE|CRITICAL|WARN|WARNING|INFO|NOTICE|LOG|DEBUG|TRACE)(?=[\s:\]]|$)/;

/** Reads a line: a JSON log line (slog, Caddy) gives its level and message; a text line its first level word. */
export function parse(service: string, line: LogLine): Entry {
  const text = line.text.trimEnd();
  if (text.startsWith("{")) {
    try {
      const o = JSON.parse(text) as Record<string, unknown>;
      const level = typeof o.level === "string" ? LEVELS[o.level.toLowerCase()] ?? null : null;
      const msg = typeof o.msg === "string" ? o.msg : typeof o.message === "string" ? o.message : "";
      const rest = Object.entries(o)
        .filter(([k]) => !["level", "msg", "message", "time", "ts", "timestamp"].includes(k))
        .map(([k, v]) => `${k}=${typeof v === "string" ? v : JSON.stringify(v)}`);
      return { at: line.at, service, level, message: [msg, ...rest].filter(Boolean).join("  "), text };
    } catch {
      // Not JSON after all: read as text.
    }
  }
  const m = WORD.exec(text);
  return { at: line.at, service, level: (m?.[1] && LEVELS[m[1].toLowerCase()]) || null, message: text, text };
}

/** E-mail addresses and IP addresses, replaced for an export that must not carry personal data. */
export function hidePersonal(s: string) {
  return s
    .replace(/[A-Za-z0-9._%+-]+@([A-Za-z0-9-]+\.)+[A-Za-z]{2,}/g, "[email]")
    .replace(/\b(?:\d{1,3}\.){3}\d{1,3}\b/g, "[ip]")
    // IPv6: eight groups, or a shortened form with "::". Clock times such as 09:41:06 are neither.
    .replace(/(?:\b(?:[0-9a-f]{1,4}:){7}[0-9a-f]{1,4}\b|(?:\b[0-9a-f]{1,4})?(?::[0-9a-f]{1,4})*::(?:[0-9a-f]{1,4}:)*[0-9a-f]{1,4}\b)/gi, "[ip]");
}

/** Whether an entry matches a search: every word must appear, in the service name or the line. */
export function matches(e: Entry, query: string) {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const hay = `${e.service} ${e.text}`.toLowerCase();
  return words.every((w) => hay.includes(w));
}

/** Counts per equal slice of time, oldest first, with the worst level seen in each. */
export function buckets(entries: Entry[], from: number, to: number, n: number) {
  const out = Array.from({ length: n }, () => ({ count: 0, worst: null as Level | null }));
  const span = Math.max(1, to - from);
  const rank = { error: 3, warn: 2, info: 1, debug: 0 } as const;
  for (const e of entries) {
    const t = new Date(e.at).getTime();
    if (t < from || t > to) continue;
    const b = out[Math.min(n - 1, Math.floor(((t - from) / span) * n))];
    if (!b) continue;
    b.count++;
    if (e.level && (!b.worst || rank[e.level] > rank[b.worst])) b.worst = e.level;
  }
  return out;
}

// A cell a spreadsheet would run as a formula is kept as text.
const csvCell = (s: string) => {
  const v = /^[=+\-@\t\r]/.test(s) ? `'${s}` : s;
  return /[",\n\r]/.test(v) ? `"${v.replaceAll('"', '""')}"` : v;
};

/** The file an export downloads. */
export function render(entries: Entry[], format: "json" | "csv" | "text", hide: boolean) {
  const clean = (s: string) => (hide ? hidePersonal(s) : s);
  if (format === "json") return entries.map((e) => JSON.stringify({ at: e.at, service: e.service, level: e.level, line: clean(e.text) })).join("\n") + "\n";
  if (format === "csv") return ["at,service,level,line", ...entries.map((e) => [e.at, e.service, e.level ?? "", clean(e.text)].map(csvCell).join(","))].join("\r\n") + "\r\n";
  return entries.map((e) => `${e.at} ${e.service} ${(e.level ?? "-").toUpperCase()} ${clean(e.text)}`).join("\n") + "\n";
}
