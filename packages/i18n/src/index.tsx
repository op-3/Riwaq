import { createContext, useContext, useLayoutEffect, useMemo, type ReactNode } from "react";
import { createFormatters, type Formatters, type Lang } from "./format";
import { translate, type Messages, type Params } from "./translate";

export type { Lang, Messages, Params, Formatters };
export { createFormatters, translate };

export type T = (key: string, params?: Params) => string;
type I18n = { lang: Lang; dir: "ltr" | "rtl"; t: T; format: Formatters; setLang: (lang: Lang) => void };

const Context = createContext<I18n | null>(null);
const COOKIE = "riwaq_lang";

/** The same cookie is read by the sign-in theme, so the choice follows the person across apps. */
export function detectLang(fallback: Lang = "en"): Lang {
  const saved = document.cookie.match(/(?:^|; )riwaq_lang=(en|ar)/)?.[1];
  if (saved) return saved as Lang;
  return navigator.languages.some((l) => l.startsWith("ar")) ? "ar" : fallback;
}

export function saveLang(lang: Lang) {
  document.cookie = `${COOKIE}=${lang}; path=/; max-age=31536000; samesite=lax${location.protocol === "https:" ? "; secure" : ""}`;
}

export function I18nProvider(props: {
  lang: Lang; messages: Messages; timeZone?: string; onLangChange: (lang: Lang) => void; children: ReactNode;
}) {
  const { lang, messages, timeZone, onLangChange, children } = props;
  const dir = lang === "ar" ? "rtl" : "ltr";
  // Before the pages' own effects, which measure and scroll: turning the page around afterwards undoes them.
  useLayoutEffect(() => {
    document.documentElement.lang = lang;
    document.documentElement.dir = dir;
  }, [lang, dir]);
  const value = useMemo<I18n>(
    () => ({ lang, dir, t: (k, p) => translate(messages, lang, k, p), format: createFormatters(lang, timeZone), setLang: onLangChange }),
    [lang, dir, messages, timeZone, onLangChange],
  );
  return <Context.Provider value={value}>{children}</Context.Provider>;
}

export function useI18n(): I18n {
  const value = useContext(Context);
  if (!value) throw new Error("useI18n needs an I18nProvider");
  return value;
}
