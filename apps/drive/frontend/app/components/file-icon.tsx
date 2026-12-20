import lavender from "@riwaq/assets/brand/folders/folder-lavender.svg";
import { Icon, cx } from "@riwaq/ui";
import { kindOf } from "../lib/kinds";

/** A folder's art, or a file's type in its coloured tile. */
export function FileIcon({ item, size = 44 }: { item: { kind: string; mime: string }; size?: 36 | 44 | 56 | 96 }) {
  if (item.kind === "folder") return <img src={lavender} alt="" width={size + 12} height={size} className="shrink-0" />;
  const k = kindOf(item);
  const box = { 36: "size-36 rounded-sm", 44: "size-44 rounded-md", 56: "size-56 rounded-lg", 96: "size-96 rounded-xl" }[size];
  return <span className={cx("inline-flex shrink-0 items-center justify-center", box, k.tile)}><Icon name={k.icon} size={size >= 56 ? 28 : 20} /></span>;
}
