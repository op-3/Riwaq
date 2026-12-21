import type { Lang } from "@riwaq/i18n";

// The same locales as @riwaq/i18n: Arabic text with Western digits and the Gregorian calendar.
const LOCALE: Record<Lang, string> = { en: "en-GB", ar: "ar-u-nu-latn-ca-gregory" };

const cache = new Map<string, Intl.DateTimeFormat>();
function fmt(lang: Lang, o: Intl.DateTimeFormatOptions, timeZone?: string) {
  const key = `${lang}|${timeZone ?? ""}|${JSON.stringify(o)}`;
  let f = cache.get(key);
  if (!f) cache.set(key, (f = new Intl.DateTimeFormat(LOCALE[lang], { ...o, timeZone })));
  return f;
}

/** "Monday 21 December" */
export const longDay = (lang: Lang, d: Date, timeZone?: string) => fmt(lang, { weekday: "long", day: "numeric", month: "long" }, timeZone).format(d);
/** "21 December" */
export const dayMonth = (lang: Lang, d: Date, timeZone?: string) => fmt(lang, { day: "numeric", month: "long" }, timeZone).format(d);
/** "Thu 24 Dec" */
export const shortDay = (lang: Lang, d: Date, timeZone?: string) => fmt(lang, { weekday: "short", day: "numeric", month: "short" }, timeZone).format(d);
/** "14:00": 24-hour, as the design shows in both languages. */
export const clock = (lang: Lang, d: Date, timeZone?: string) =>
  fmt(lang, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }, timeZone).format(d);

/** The calendar day of a moment in the browser's time zone, as YYYY-MM-DD: for grouping. */
const ymd = new Intl.DateTimeFormat("en-CA", { year: "numeric", month: "2-digit", day: "2-digit" });
export const dayKey = (d: Date) => ymd.format(d);

/** Midnight at the start of today, in the browser's time zone. */
export function startOfToday(now = new Date()): Date {
  const d = new Date(now);
  d.setHours(0, 0, 0, 0);
  return d;
}

/** The part of the day, for a greeting. */
export const partOfDay = (now = new Date()): "morning" | "afternoon" | "evening" =>
  now.getHours() < 12 ? "morning" : now.getHours() < 18 ? "afternoon" : "evening";

/** The browser's time zone, the default for a new meeting. */
export const localZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";

/** The wall-clock date and time of a moment in a time zone: "2026-12-21", "14:00". */
export function wallClock(d: Date, timeZone: string): { date: string; time: string } {
  const p = Object.fromEntries(new Intl.DateTimeFormat("en-CA", { timeZone, year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hourCycle: "h23" })
    .formatToParts(d).map((x) => [x.type, x.value]));
  return { date: `${p.year}-${p.month}-${p.day}`, time: `${p.hour}:${p.minute}` };
}

/** The moment a wall-clock date and time names in a time zone. A time skipped by a clock change moves forward by the gap. */
export function fromWallClock(date: string, time: string, timeZone: string): Date {
  const [y, mo, d] = date.split("-").map(Number);
  const [h, mi] = time.split(":").map(Number);
  const want = Date.UTC(y!, mo! - 1, d!, h!, mi!);
  let at = want;
  // Two rounds settle it: the zone's offset at the guess, then at the corrected moment.
  for (let i = 0; i < 2; i++) {
    const w = wallClock(new Date(at), timeZone);
    const [wy, wmo, wd] = w.date.split("-").map(Number);
    const [wh, wmi] = w.time.split(":").map(Number);
    at += want - Date.UTC(wy!, wmo! - 1, wd!, wh!, wmi!);
  }
  return new Date(at);
}

/** "Muscat (GMT+4)" */
export function zoneName(timeZone: string, at = new Date()): string {
  const off = new Intl.DateTimeFormat("en-GB", { timeZone, timeZoneName: "shortOffset" }).formatToParts(at).find((x) => x.type === "timeZoneName")?.value ?? "GMT";
  const city = timeZone.split("/").pop()!.replaceAll("_", " ");
  return `${city} (${off})`;
}
