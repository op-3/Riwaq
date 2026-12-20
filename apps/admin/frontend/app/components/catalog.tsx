import drive from "@riwaq/assets/brand/app-icons/drive.svg";
import { IconTile } from "@riwaq/ui";
import type { CatalogApp } from "../lib/api";

const ICONS: Record<string, string> = { drive };

/** A product's own icon, or a plain tile for a product this build has no icon for. */
export function CatalogIcon({ id, size }: { id: string; size: number }) {
  const src = ICONS[id];
  return src ? <img src={src} alt="" width={size} height={size} className="shrink-0" /> : <IconTile icon="app-window" size={size} tone="strong" />;
}

/** The name and summary the release's catalog gives, in the page's language, else in English, else the ID. */
export const catalogName = (a: CatalogApp | undefined, id: string, lang: string) => a?.name[lang] || a?.name.en || id;
export const catalogSummary = (a: CatalogApp, lang: string) => a.summary?.[lang] || a.summary?.en || "";
