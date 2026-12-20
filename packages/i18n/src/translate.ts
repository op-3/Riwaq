import type { Lang } from "./format";

export type Messages = { [key: string]: string | Messages };
export type Params = Record<string, string | number>;

const plural: Record<Lang, Intl.PluralRules> = { en: new Intl.PluralRules("en"), ar: new Intl.PluralRules("ar") };
const number: Record<Lang, Intl.NumberFormat> = { en: new Intl.NumberFormat("en"), ar: new Intl.NumberFormat("ar-u-nu-latn") };

// Isolates keep names, addresses and file names from reordering the sentence around them.
const FSI = "\u2068";
const PDI = "\u2069";

/**
 * Looks up "a.b.c". When params.count is given and the entry is an object, the CLDR plural
 * form is used: { one, two, few, many, other } in Arabic, { one, other } in English.
 */
export function translate(messages: Messages, lang: Lang, key: string, params?: Params): string {
  let node: string | Messages | undefined = messages;
  for (const part of key.split(".")) node = typeof node === "object" ? node[part] : undefined;
  if (typeof node === "object") {
    const count = params?.count;
    const form: string | Messages | undefined =
      typeof count === "number" ? ((count === 0 ? node.zero : undefined) ?? node[plural[lang].select(count)] ?? node.other) : undefined;
    node = form;
  }
  if (typeof node !== "string") return key;
  if (!params) return node;
  return node.replace(/\{(\w+)\}/g, (whole, name: string) => {
    const v = params[name];
    if (v === undefined) return whole;
    return typeof v === "number" ? number[lang].format(v) : `${FSI}${v}${PDI}`;
  });
}
