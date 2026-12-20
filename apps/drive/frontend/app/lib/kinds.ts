import type { IconName } from "@riwaq/ui";

/** How a kind of file is drawn: its icon, and the colours of its tile and of its card's art. */
export type Kind = { key: string; icon: IconName; tile: string; art: string };

const KINDS: Record<string, Kind> = {
  folder: { key: "folder", icon: "folder", tile: "bg-lav-soft text-violet", art: "bg-lav-soft" },
  spreadsheet: { key: "spreadsheet", icon: "file-spreadsheet", tile: "bg-ok-bg text-ok", art: "bg-ok-bg" },
  pdf: { key: "pdf", icon: "file-text", tile: "bg-bad-bg text-bad", art: "bg-blush" },
  document: { key: "document", icon: "file-text", tile: "bg-lav-soft text-violet", art: "bg-lav-soft" },
  presentation: { key: "presentation", icon: "presentation", tile: "bg-warn-bg text-warn", art: "bg-warn-bg" },
  image: { key: "image", icon: "image", tile: "bg-blush text-violet", art: "bg-blush" },
  video: { key: "video", icon: "film", tile: "bg-ink text-on-dark", art: "bg-ink-2" },
  audio: { key: "audio", icon: "music", tile: "bg-lav text-ink", art: "bg-lav" },
  archive: { key: "archive", icon: "file-archive", tile: "bg-subtle text-muted", art: "bg-subtle" },
  text: { key: "text", icon: "file-text", tile: "bg-subtle text-muted", art: "bg-subtle" },
  other: { key: "other", icon: "file", tile: "bg-subtle text-muted", art: "bg-subtle" },
};

const PREFIXES: [string, string][] = [
  ["application/vnd.openxmlformats-officedocument.spreadsheetml", "spreadsheet"], ["application/vnd.ms-excel", "spreadsheet"],
  ["application/vnd.oasis.opendocument.spreadsheet", "spreadsheet"], ["text/csv", "spreadsheet"],
  ["application/pdf", "pdf"],
  ["application/vnd.openxmlformats-officedocument.wordprocessingml", "document"], ["application/msword", "document"],
  ["application/vnd.oasis.opendocument.text", "document"], ["application/rtf", "document"],
  ["application/vnd.openxmlformats-officedocument.presentationml", "presentation"], ["application/vnd.ms-powerpoint", "presentation"],
  ["application/vnd.oasis.opendocument.presentation", "presentation"],
  ["image/", "image"], ["video/", "video"], ["audio/", "audio"],
  ["application/zip", "archive"], ["application/x-7z", "archive"], ["application/x-tar", "archive"], ["application/gzip", "archive"], ["application/vnd.rar", "archive"],
  ["text/", "text"],
];

export function kindOf(it: { kind: string; mime: string }): Kind {
  if (it.kind === "folder") return KINDS.folder!;
  const hit = PREFIXES.find(([p]) => it.mime.startsWith(p));
  return KINDS[hit?.[1] ?? "other"]!;
}
