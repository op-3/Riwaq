import drive from "@riwaq/assets/brand/app-icons/drive.svg";
import meet from "@riwaq/assets/brand/app-icons/meet.svg";
import { IconTile, type IconName } from "@riwaq/ui";
import type { CatalogApp } from "../lib/api";

const ICONS: Record<string, string> = { drive, meet };
const TILES: Record<string, IconName> = { "meet-captions": "captions", "meet-media": "server", "meet-recording": "file-video" };

/** A product's own icon, or a plain tile for a product this build has no icon for. */
export function CatalogIcon({ id, size }: { id: string; size: number }) {
  const src = ICONS[id];
  return src ? <img src={src} alt="" width={size} height={size} className="shrink-0" /> : <IconTile icon={TILES[id] ?? "app-window"} size={size} tone="strong" />;
}

/** A part works inside its product: it has no address, no access list and no page of its own. */
export const isPart = (a: CatalogApp) => a.path === "/";
/** What an app needs that is not installed, among the apps of the catalog. */
export const unmet = (a: CatalogApp, all: CatalogApp[]) => (a.needs ?? []).map((n) => all.find((x) => x.id === n)).filter((x): x is CatalogApp => Boolean(x && !x.installed));

/** The name and summary the release's catalog gives, in the page's language, else in English, else the ID. */
export const catalogName = (a: CatalogApp | undefined, id: string, lang: string) => a?.name[lang] || a?.name.en || id;
export const catalogSummary = (a: CatalogApp, lang: string) => a.summary?.[lang] || a.summary?.en || "";
