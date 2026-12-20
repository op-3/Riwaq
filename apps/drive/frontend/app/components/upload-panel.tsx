import { useEffect, useRef, useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Button, Icon, IconButton, cx } from "@riwaq/ui";
import { uploads, useUploads, type Task } from "../lib/uploads";
import { FileIcon } from "./file-icon";

/** The floating panel that follows uploads while the person keeps working in Drive. */
export function UploadPanel() {
  const { t, format } = useI18n();
  const tasks = useUploads();
  const [open, setOpen] = useState(true);
  const [, tick] = useState(0);
  useEffect(() => { void uploads.recover(); }, []);
  const active = tasks.some((x) => x.state === "running" || x.state === "waiting");
  // The speed and time left change while bytes move, not only when a part ends.
  useEffect(() => {
    if (!active) return;
    const id = setInterval(() => tick((n) => n + 1), 1000);
    return () => clearInterval(id);
  }, [active]);
  if (!tasks.length) return null;

  const counted = tasks.filter((x) => x.state !== "cancelled");
  const size = counted.reduce((s, x) => s + x.size, 0);
  const sent = counted.reduce((s, x) => s + (x.state === "done" ? x.size : x.sent), 0);
  const share = size ? sent / size : 1;
  const speed = uploads.speed();
  const left = speed && active ? Math.max(1, Math.round((size - sent) / speed / 60)) : null;
  const paused = !active && tasks.some((x) => x.state === "paused");
  const failed = tasks.filter((x) => x.state === "failed").length;
  const quota = tasks.some((x) => x.error === "quota_exceeded" || x.error === "organization_quota_exceeded");
  const offline = tasks.some((x) => x.state === "offline");
  const done = !active && !paused && !offline && tasks.every((x) => ["done", "cancelled", "failed", "conflict", "lost"].includes(x.state));

  const title = offline ? t("uploads.offline")
    : quota ? t("uploads.quota")
    : paused ? t("uploads.paused", { n: format.number(counted.length) })
    : done ? (failed ? t("uploads.someFailed", { count: failed, n: failed }) : t("uploads.done", { count: counted.filter((x) => x.state === "done").length, n: counted.filter((x) => x.state === "done").length }))
    : t("uploads.running", { n: format.number(counted.length), percent: format.percent(share) });
  const sub = offline ? t("uploads.offlineHint")
    : quota ? t("uploads.quotaHint")
    : active && speed ? t("uploads.speed", { speed: format.bytes(speed), minutes: format.number(left ?? 1) })
    : active ? t("uploads.starting") : null;

  return (
    <section aria-label={t("uploads.label")} className="fixed end-12 bottom-[calc(96px+env(safe-area-inset-bottom))] z-40 w-[calc(100vw-24px)] overflow-hidden rounded-2xl bg-surface shadow-dialog md:end-36 md:bottom-36 md:w-420">
      <div className="bg-ink px-18 pt-16 pb-14 text-on-dark">
        <div className="flex items-start gap-8">
          <div className="min-w-0 flex-1" aria-live="polite">
            <h2 className="text-card">{title}</h2>
            {sub && <p className="text-small text-on-dark-muted">{sub}</p>}
          </div>
          {active && <IconButton icon="pause" kind="dark" label={t("uploads.pauseAll")} onClick={uploads.pauseAll} />}
          {(paused || offline) && <IconButton icon="play" kind="dark" label={t("uploads.resumeAll")} onClick={uploads.resumeAll} />}
          <IconButton icon="chevron-down" kind="dark" label={open ? t("uploads.collapse") : t("uploads.expand")} onClick={() => setOpen(!open)} className={cx(!open && "rotate-180")} />
          {!active && <IconButton icon="x" kind="dark" label={t("uploads.close")} onClick={uploads.clearFinished} />}
        </div>
        <div className="mt-10 h-6 overflow-hidden rounded-pill bg-ink-3" role="progressbar" aria-label={t("uploads.total")} aria-valuenow={Math.round(share * 100)} aria-valuemin={0} aria-valuemax={100}>
          <div className={cx("h-full rounded-pill", quota ? "bg-bad-dot" : "bg-lav-deep")} style={{ inlineSize: `${share * 100}%` }} />
        </div>
      </div>
      {open && <ul className="max-h-[min(360px,50dvh)] overflow-y-auto py-6">{tasks.map((x) => <Row key={x.id} task={x} />)}</ul>}
    </section>
  );
}

function Row({ task: x }: { task: Task }) {
  const { t, format } = useI18n();
  const pick = useRef<HTMLInputElement>(null);
  const item = { kind: "file", mime: guess(x.name) };
  const status = {
    waiting: t("uploads.waiting"),
    running: t("uploads.progress", { sent: format.bytes(x.sent), size: format.bytes(x.size) }),
    paused: t("uploads.pausedAt", { sent: format.bytes(x.sent), size: format.bytes(x.size) }),
    offline: t("uploads.waitingForNetwork"),
    conflict: t("uploads.conflict"),
    done: x.folderName ? t("uploads.uploadedTo", { folder: x.folderName }) : t("uploads.uploaded"),
    failed: t(`uploads.error.${x.error ?? "other"}`) === `uploads.error.${x.error}` ? t("uploads.error.other") : t(`uploads.error.${x.error ?? "other"}`),
    cancelled: t("uploads.cancelled"),
    lost: t("uploads.lost"),
  }[x.state];
  return (
    <li className="flex items-center gap-12 px-18 py-10">
      <FileIcon item={item} size={36} />
      <div className="min-w-0 flex-1">
        <p dir="auto" className="truncate text-body">{x.name}</p>
        {(x.state === "running" || x.state === "paused") && (
          <div className="my-4 h-4 overflow-hidden rounded-pill bg-line"><div className="h-full rounded-pill bg-lav-deep" style={{ inlineSize: `${x.size ? (x.sent / x.size) * 100 : 0}%` }} /></div>
        )}
        <p className={cx("truncate text-caption", x.state === "failed" ? "text-bad" : "text-muted")}><bdi>{status}</bdi></p>
        {x.state === "conflict" && (
          <div className="mt-6 flex flex-wrap gap-6">
            <Button kind="secondary" onClick={() => uploads.choose(x.id, "rename")}>{t("uploads.keepBoth")}</Button>
            <Button kind="secondary" onClick={() => uploads.choose(x.id, "version")}>{t("uploads.replace")}</Button>
            <Button kind="ghost" onClick={() => void uploads.cancel(x.id)}>{t("uploads.skip")}</Button>
          </div>
        )}
      </div>
      {x.state === "running" && <IconButton icon="pause" kind="ghost" label={t("uploads.pause")} onClick={() => uploads.pause(x.id)} />}
      {(x.state === "paused" || x.state === "offline") && <IconButton icon="play" kind="ghost" label={t("uploads.resume")} onClick={() => uploads.resume(x.id)} />}
      {x.state === "failed" && x.file && <IconButton icon="rotate-ccw" kind="ghost" label={t("uploads.retry")} onClick={() => uploads.resume(x.id)} />}
      {x.state === "lost" && (
        <>
          <input ref={pick} type="file" hidden onChange={(e) => { const f = e.target.files?.[0]; if (f) void uploads.reattach(x.id, f); e.target.value = ""; }} />
          <Button kind="secondary" onClick={() => pick.current?.click()}>{t("uploads.chooseAgain")}</Button>
        </>
      )}
      {["waiting", "running", "paused", "offline", "lost", "failed"].includes(x.state) && <IconButton icon="x" kind="ghost" label={t("uploads.cancel")} onClick={() => void uploads.cancel(x.id)} />}
      {x.state === "done" && <Icon name="circle-check" className="text-ok" label={t("uploads.uploaded")} />}
    </li>
  );
}

/** The icon is chosen by the name before the server has decided the type. */
function guess(name: string) {
  const ext = name.slice(name.lastIndexOf(".") + 1).toLowerCase();
  const map: Record<string, string> = {
    pdf: "application/pdf", xlsx: "application/vnd.ms-excel", xls: "application/vnd.ms-excel", csv: "text/csv", docx: "application/msword", doc: "application/msword",
    pptx: "application/vnd.ms-powerpoint", ppt: "application/vnd.ms-powerpoint", zip: "application/zip", txt: "text/plain",
  };
  if (map[ext]) return map[ext]!;
  if (["png", "jpg", "jpeg", "gif", "webp", "heic", "svg"].includes(ext)) return "image/";
  if (["mp4", "mov", "webm", "mkv"].includes(ext)) return "video/";
  if (["mp3", "m4a", "wav", "ogg", "flac"].includes(ext)) return "audio/";
  return "";
}
