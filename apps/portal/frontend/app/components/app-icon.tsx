import drive from "@riwaq/assets/brand/app-icons/drive.svg";
import meet from "@riwaq/assets/brand/app-icons/meet.svg";
import type { T } from "@riwaq/i18n";
import { IconTile, cx } from "@riwaq/ui";

const ICONS: Record<string, string> = { drive, meet };

/** A product's own icon, or a plain tile for a product this build has no icon for. */
export function AppIcon({ id, size, dim }: { id: string; size: number; dim?: boolean }) {
  const src = ICONS[id];
  return src
    ? <img src={src} alt="" width={size} height={size} className={cx("shrink-0", dim && "opacity-55 grayscale-[40%]")} />
    : <IconTile icon="app-window" size={size} tone="strong" />;
}

/** A product's name in the page's language; a product this build does not know by name is shown by its ID. */
export function appName(t: T, id: string) {
  const name = t(`apps.${id}`);
  return name === `apps.${id}` ? id : name;
}
