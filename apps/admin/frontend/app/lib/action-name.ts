import { useI18n } from "@riwaq/i18n";

/** An action from a newer version of a product has no text yet. Its key is better than nothing. */
export function useActionName() {
  const { t } = useI18n();
  return (a: string) => { const key = `audit.actions.${a.replaceAll(".", "_")}`, text = t(key); return text === key ? a : text; };
}
