import { useI18n } from "@riwaq/i18n";
import { Button, cx } from "@riwaq/ui";
import type { Line } from "../lib/setup";

const LEVEL: Record<string, string> = { error: "text-pink", warn: "text-warn-bg", info: "text-lav" };

/** The install's own log, in the dark panel of the approved screens. */
export function LogLines({ lines, label }: { lines: Line[]; label: string }) {
  const { format } = useI18n();
  return (
    <div role="log" aria-label={label} className="max-h-[52dvh] overflow-auto rounded-2xl bg-ink px-20 py-16 text-small text-on-dark" dir="ltr">
      {lines.map((l, i) => (
        <div key={i} className="grid grid-cols-[72px_56px_1fr] gap-12 py-6">
          <span className="text-on-dark-muted tabular-nums">{format.time(l.at)}</span>
          <span className={cx("font-medium uppercase", LEVEL[l.level] ?? "text-lav")}>{l.level}</span>
          <span className="break-words">{l.text}</span>
        </div>
      ))}
    </div>
  );
}

/** The log as a text file, made in the browser from what the page already has. */
export function DownloadLog({ lines }: { lines: Line[] }) {
  const { t } = useI18n();
  const save = () => {
    const text = lines.map((l) => `${l.at}\t${l.level.toUpperCase()}\t${l.text}`).join("\n") + "\n";
    const a = document.createElement("a"), url = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
    a.href = url;
    a.download = "riwaq-setup.log";
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 60_000);
  };
  return <Button kind="secondary" icon="download" disabled={!lines.length} onClick={save}>{t("setup.log.download")}</Button>;
}
