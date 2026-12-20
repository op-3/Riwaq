export type Lang = "en" | "ar";

// Arabic text with Western digits and the Gregorian calendar, as the design requires.
const LOCALE: Record<Lang, string> = { en: "en-GB", ar: "ar-u-nu-latn-ca-gregory" };

const BYTE_UNITS: Record<Lang, string[]> = {
  en: ["B", "KB", "MB", "GB", "TB", "PB"],
  ar: ["بايت", "ك.ب", "م.ب", "ج.ب", "ت.ب", "ب.ب"],
};

const cache = new Map<string, Intl.DateTimeFormat>();
function dateFormat(lang: Lang, timeZone: string | undefined, options: Intl.DateTimeFormatOptions) {
  const key = `${lang}|${timeZone}|${JSON.stringify(options)}`;
  let f = cache.get(key);
  if (!f) cache.set(key, (f = new Intl.DateTimeFormat(LOCALE[lang], { ...options, timeZone })));
  return f;
}

export function createFormatters(lang: Lang, timeZone?: string) {
  const locale = LOCALE[lang];
  const number = new Intl.NumberFormat(locale);
  const relative = new Intl.RelativeTimeFormat(locale, { numeric: "auto" });
  const dayKey = (d: Date) => dateFormat("en", timeZone, { year: "numeric", month: "2-digit", day: "2-digit" }).format(d);
  const toDate = (v: Date | string | number) => (v instanceof Date ? v : new Date(v));

  const time = (v: Date | string | number) =>
    dateFormat(lang, timeZone, { hour: "numeric", minute: "2-digit", hourCycle: "h23" }).format(toDate(v))
      .replace(/^0(?=\d:)/, ""); // ICU pads Arabic hours; the design shows 9:41 in both languages.
  const date = (v: Date | string | number) =>
    dateFormat(lang, timeZone, { day: "numeric", month: "short", year: "numeric" }).format(toDate(v));

  return {
    number: (v: number) => number.format(v),
    percent: (v: number, digits = 0) => new Intl.NumberFormat(locale, { style: "percent", maximumFractionDigits: digits }).format(v),
    time,
    date,
    dateTime: (v: Date | string | number) => `${date(v)}${lang === "ar" ? "، " : ", "}${time(v)}`,
    /** Time for today, "yesterday", otherwise the date. */
    when(v: Date | string | number, now = new Date()) {
      const d = toDate(v);
      if (dayKey(d) === dayKey(now)) return time(d);
      if (dayKey(d) === dayKey(new Date(now.getTime() - 86_400_000))) return relative.format(-1, "day");
      return date(d);
    },
    ago(v: Date | string | number, now = Date.now()) {
      const s = Math.round((toDate(v).getTime() - now) / 1000);
      const abs = Math.abs(s);
      if (abs < 60) return relative.format(0, "second");
      if (abs < 3600) return relative.format(Math.trunc(s / 60), "minute");
      if (abs < 86_400) return relative.format(Math.trunc(s / 3600), "hour");
      return relative.format(Math.trunc(s / 86_400), "day");
    },
    /** Binary units (1 GB = 1024^3), the same base the quota engine uses. */
    bytes(v: number) {
      const i = v < 1024 ? 0 : Math.min(Math.floor(Math.log2(v) / 10), BYTE_UNITS.en.length - 1);
      const n = v / 1024 ** i;
      return `${new Intl.NumberFormat(locale, { maximumFractionDigits: i === 0 || n >= 100 ? 0 : 1 }).format(n)} ${BYTE_UNITS[lang][i]}`;
    },
  };
}
export type Formatters = ReturnType<typeof createFormatters>;
