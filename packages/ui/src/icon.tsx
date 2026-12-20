import sprite from "@riwaq/assets/sprite.svg?url";
import type { IconName } from "@riwaq/assets/icon-names";
import { cx } from "./cx";

export type { IconName };

const DIRECTIONAL = new Set<IconName>(["arrow-left", "arrow-right", "chevron-left", "chevron-right", "log-in", "log-out", "send", "external-link"]);

/** Decorative by default. Pass `label` only when the icon is the whole message. */
export function Icon({ name, size = 18, label, className }: { name: IconName; size?: number; label?: string; className?: string }) {
  return (
    <svg width={size} height={size} fill="none" stroke="currentColor" strokeWidth={1.75} strokeLinecap="round" strokeLinejoin="round"
      className={cx("shrink-0", DIRECTIONAL.has(name) && "flip-rtl", className)} role={label ? "img" : undefined} aria-label={label} aria-hidden={label ? undefined : true}>
      <use href={`${sprite}#${name}`} />
    </svg>
  );
}

export function Spinner({ size = 16 }: { size?: number }) {
  return <Icon name="loader-circle" size={size} className="animate-spin" />;
}
