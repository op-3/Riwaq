import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Button, DataList, IconButton, Spinner, useToast, cx } from "@riwaq/ui";
import { api, contentURL, showURL, type Access, type Details, type Item, type PreviewInfo, type Version } from "../lib/api";
import { topOf, useMe } from "../lib/place";
import { FileIcon } from "./file-icon";

/**
 * A file shown on its own, over everything: images, PDF, video, audio and text from the file itself, office
 * documents as the PDF Drive made of them. The arrows go through the other files of the list it was opened from.
 */
export function Previewer({ item, list, onClose, onShare, onStar }: {
  item: Item; list: Item[]; onClose: () => void; onShare: (it: Item) => void; onStar: (it: Item, on: boolean) => void;
}) {
  const { t, format, dir } = useI18n();
  const ref = useRef<HTMLDialogElement>(null);
  const [current, setCurrent] = useState(item);
  const [info, setInfo] = useState(false);
  const [page, setPage] = useState<{ n: number; of: number } | null>(null);
  const swipe = useRef<number | null>(null);
  const files = list.filter((x) => x.kind === "file");
  const at = files.findIndex((x) => x.id === current.id);
  const go = useCallback((step: number) => {
    const next = files[at + step];
    if (next) { setCurrent(next); setPage(null); }
  }, [files, at]);

  useEffect(() => {
    const d = ref.current!;
    d.showModal();
    return () => d.close();
  }, []);
  useEffect(() => {
    // Left and right follow the reading direction: in Arabic the next file is on the left.
    const key = (e: KeyboardEvent) => {
      if ((e.target as HTMLElement).closest("input, textarea, select, video, audio")) return;
      if (e.key === "ArrowRight") go(dir === "rtl" ? -1 : 1);
      if (e.key === "ArrowLeft") go(dir === "rtl" ? 1 : -1);
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, [go, dir]);

  const download = () => {
    const a = document.createElement("a");
    a.href = contentURL(current.id);
    a.download = "";
    document.body.append(a);
    a.click();
    a.remove();
  };
  const manage = current.role === "manager" || current.role === "owner";
  return (
    <dialog ref={ref} aria-label={current.name} onCancel={(e) => { e.preventDefault(); onClose(); }}
      className="m-0 h-dvh max-h-none w-screen max-w-none bg-ink p-0 text-on-dark backdrop:bg-ink">
      <div className="flex h-full flex-col">
        <header className="flex items-center gap-12 px-12 py-12 md:px-24">
          <IconButton icon="x" kind="dark" label={t("preview.close")} onClick={onClose} />
          <FileIcon item={current} size={44} />
          <div className="min-w-0 flex-1">
            <h2 dir="auto" className="truncate font-medium">{current.name}</h2>
            <p className="text-small text-on-dark-muted">
              {[page ? t("preview.page", { n: page.n, of: page.of }) : null, PREVIEWED_AS_PDF(current.name) ? t("preview.viewOnly") : null].filter(Boolean).join(" · ") || format.bytes(current.size)}
            </p>
          </div>
          <IconButton icon="star" kind="dark" label={current.favorite ? t("actions.unstar") : t("actions.star")} aria-pressed={current.favorite}
            onClick={() => { onStar(current, !current.favorite); setCurrent({ ...current, favorite: !current.favorite }); }} className="max-md:hidden" />
          <IconButton icon="download" kind="dark" label={t("actions.download")} disabled={!!current.locked} onClick={download} />
          <IconButton icon="info" kind="dark" label={t("preview.info")} aria-pressed={info} onClick={() => setInfo(!info)} />
          <Button kind="accent" icon="share-2" onClick={() => onShare(current)} className="max-md:hidden">{manage ? t("actions.share") : t("actions.whoHasAccess")}</Button>
        </header>
        <div className="relative flex min-h-0 flex-1 items-stretch">
          <Arrow side="back" disabled={at <= 0} onClick={() => go(-1)} />
          <div className="flex min-w-0 flex-1 flex-col"
            onTouchStart={(e) => { swipe.current = e.touches.length === 1 ? e.touches[0]!.clientX : null; }}
            onTouchEnd={(e) => {
              // A swipe on a phone, where the arrows are hidden: towards the reading direction goes forward.
              const from = swipe.current, to = e.changedTouches[0]?.clientX;
              swipe.current = null;
              if (from === null || to === undefined || Math.abs(to - from) < 60) return;
              go((to < from) === (dir === "rtl") ? -1 : 1);
            }}>
            <Body key={current.id} item={current} onPage={setPage} onDownload={download} />
          </div>
          <Arrow side="next" disabled={at < 0 || at >= files.length - 1} onClick={() => go(1)} />
          {info && <InfoCard item={current} onClose={() => setInfo(false)} />}
        </div>
      </div>
    </dialog>
  );
}

const PREVIEWED_AS_PDF = (name: string) => /\.(docx?|odt|rtf|xlsx?|ods|pptx?|odp)$/i.test(name);

function Arrow({ side, disabled, onClick }: { side: "back" | "next"; disabled: boolean; onClick: () => void }) {
  const { t } = useI18n();
  return (
    <div className="flex w-56 shrink-0 items-center justify-center max-md:hidden">
      {/* chevron-left is turned over in Arabic by the icon set, so "back" always points backwards. */}
      <IconButton icon={side === "back" ? "chevron-left" : "chevron-right"} kind="dark" disabled={disabled} onClick={onClick}
        label={side === "back" ? t("preview.previous") : t("preview.next")} />
    </div>
  );
}

function Body({ item, onPage, onDownload }: { item: Item; onPage: (p: { n: number; of: number } | null) => void; onDownload: () => void }) {
  const { t, format } = useI18n();
  const [p, setP] = useState<PreviewInfo | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true, timer: ReturnType<typeof setTimeout>;
    const ask = () => api.get<PreviewInfo>(`/items/${item.id}/preview`).then((x) => {
      if (!live) return;
      setP(x);
      // An office document's PDF is made in the background: asked again until it is there.
      if (x.state === "pending") timer = setTimeout(ask, 2000);
      // A file waiting for the malware scan opens once it is found clean.
      if (x.state === "locked" && x.reason === "scan_pending") timer = setTimeout(ask, 5000);
    }, () => live && setFailed(true));
    void ask();
    return () => { live = false; clearTimeout(timer); };
  }, [item.id]);
  if (failed) return <Notice title={t("errors.other")} onDownload={onDownload} item={item} />;
  if (!p) return <Center><Spinner /></Center>;
  const src = showURL(item.id, p.versionId);
  if (p.kind === "none") return <Notice title={t("preview.noneTitle")} hint={t("preview.noneHint")} onDownload={onDownload} item={item} />;
  if (p.state === "unavailable") return <Notice title={t("preview.unavailableTitle")} hint={t("preview.unavailableHint")} onDownload={onDownload} item={item} />;
  if (p.state === "locked") return <Notice title={t(`preview.locked.${p.reason}`)} hint={t(`errors.${p.reason}`)} item={item} />;
  if (p.state === "failed") return <Notice title={t("preview.failedTitle")} hint={t(`preview.reason.${p.reason ?? "failed"}`)} onDownload={onDownload} item={item} />;
  if (p.state === "pending") return <Center><Spinner /><p className="mt-12 text-small text-on-dark-muted">{t("preview.preparing")}</p></Center>;
  switch (p.kind) {
    case "image":
      return <Center><img src={src} alt={item.name} className="max-h-full max-w-full rounded-md object-contain" /></Center>;
    case "video":
      return <Center><video src={src} controls preload="metadata" className="max-h-full max-w-full rounded-lg bg-ink-2" aria-label={item.name} /></Center>;
    case "audio":
      return (
        <Center>
          <FileIcon item={item} size={96} />
          <p dir="auto" className="mt-16 font-medium">{item.name}</p>
          <p className="text-small text-on-dark-muted">{format.bytes(item.size)}</p>
          <audio src={src} controls preload="metadata" className="mt-24 w-full max-w-480" aria-label={item.name} />
        </Center>
      );
    case "text":
      return <TextView src={src} size={item.size} />;
    default:
      return <PdfView src={src} onPage={onPage} />;
  }
}

function Center({ children }: { children: ReactNode }) {
  return <div className="flex min-h-0 flex-1 flex-col items-center justify-center p-16">{children}</div>;
}

function Notice({ title, hint, item, onDownload }: { title: string; hint?: string; item: Item; onDownload?: () => void }) {
  const { t, format } = useI18n();
  return (
    <Center>
      <FileIcon item={item} size={96} />
      <h3 className="mt-24 text-center text-section">{title}</h3>
      {hint && <p className="mt-8 max-w-480 text-center text-small text-on-dark-muted">{hint}</p>}
      {onDownload && <Button kind="accent" icon="download" onClick={onDownload} className="mt-20">{t("preview.downloadSize", { size: format.bytes(item.size) })}</Button>}
    </Center>
  );
}

/** The bar under a document: page, zoom and full screen. */
function Controls({ children }: { children: ReactNode }) {
  return <div className="mx-auto my-16 flex items-center gap-4 rounded-pill bg-ink-2 p-6 text-small">{children}</div>;
}

const ZOOMS = [50, 75, 100, 125, 150, 200, 300];

function useZoom() {
  const [zoom, setZoom] = useState(100);
  const i = ZOOMS.indexOf(zoom);
  return { zoom, out: () => setZoom(ZOOMS[Math.max(0, i - 1)]!), in: () => setZoom(ZOOMS[Math.min(ZOOMS.length - 1, i + 1)]!), min: i === 0, max: i === ZOOMS.length - 1 };
}

function ZoomButtons({ z, full }: { z: ReturnType<typeof useZoom>; full: () => void }) {
  const { t, format } = useI18n();
  return (
    <>
      <IconButton icon="zoom-out" kind="dark" label={t("preview.zoomOut")} disabled={z.min} onClick={z.out} />
      <span className="w-56 text-center tabular-nums" aria-live="polite">{format.number(z.zoom)}%</span>
      <IconButton icon="zoom-in" kind="dark" label={t("preview.zoomIn")} disabled={z.max} onClick={z.in} />
      <IconButton icon="maximize" kind="dark" label={t("preview.fullScreen")} onClick={full} />
    </>
  );
}

const fullScreen = (el: HTMLElement | null) => () => { if (document.fullscreenElement) void document.exitFullscreen(); else void el?.requestFullscreen(); };

// The first 512 KiB of a text file is shown; more is downloaded.
const TEXT_SHOWN = 512 * 1024;

function TextView({ src, size }: { src: string; size: number }) {
  const { t, format } = useI18n();
  const toast = useToast();
  const [text, setText] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const z = useZoom();
  useEffect(() => {
    let live = true;
    fetch(src, { headers: size > TEXT_SHOWN ? { Range: `bytes=0-${TEXT_SHOWN - 1}` } : {} })
      .then((r) => (r.ok ? r.arrayBuffer() : Promise.reject(new Error(String(r.status)))))
      .then((b) => live && setText(new TextDecoder("utf-8").decode(b)), () => live && setFailed(true));
    return () => { live = false; };
  }, [src, size]);
  if (failed) return <Center><p>{t("errors.other")}</p></Center>;
  if (text === null) return <Center><Spinner /></Center>;
  const lines = text.split(/\r?\n/);
  return (
    <>
      <div ref={box} className="mx-auto mt-8 min-h-0 w-full max-w-1240 flex-1 overflow-auto rounded-xl bg-surface p-24 text-text">
        <table className="font-mono" style={{ fontSize: `${(14 * z.zoom) / 100}px` }}>
          <tbody>
            {lines.map((l, i) => (
              <tr key={i}><td className="select-none pe-24 text-end align-top text-faint tabular-nums">{format.number(i + 1)}</td><td dir="auto" className="whitespace-pre-wrap break-all">{l}</td></tr>
            ))}
          </tbody>
        </table>
        {size > TEXT_SHOWN && <p className="mt-16 text-small text-muted">{t("preview.textCut", { shown: format.bytes(TEXT_SHOWN), size: format.bytes(size) })}</p>}
      </div>
      <Controls>
        <span className="px-12">UTF-8</span>
        <IconButton icon="copy" kind="dark" label={t("preview.copy")} onClick={() => { void navigator.clipboard.writeText(text).then(() => toast({ text: t("preview.copied") })); }} />
        <ZoomButtons z={z} full={fullScreen(box.current)} />
      </Controls>
    </>
  );
}

type Pdf = import("pdfjs-dist").PDFDocumentProxy;

function PdfView({ src, onPage }: { src: string; onPage: (p: { n: number; of: number } | null) => void }) {
  const { t, format } = useI18n();
  const [doc, setDoc] = useState<Pdf | null>(null);
  const [failed, setFailed] = useState(false);
  const [n, setN] = useState(1);
  const z = useZoom();
  const canvas = useRef<HTMLCanvasElement>(null);
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    let live = true, loading: { destroy: () => Promise<void> } | null = null;
    void (async () => {
      try {
        // Loaded only when a PDF is shown. Nothing in the document runs (pdf.js has no scripting here and the page's
        // policy allows no eval); fonts are drawn as shapes, so no font is installed from the document.
        const pdfjs = await import("pdfjs-dist");
        pdfjs.GlobalWorkerOptions.workerSrc = (await import("pdfjs-dist/build/pdf.worker.min.mjs?url")).default;
        const task = pdfjs.getDocument({ url: src, disableFontFace: true, enableXfa: false, withCredentials: true });
        loading = task;
        const loaded = await task.promise;
        if (live) setDoc(loaded);
      } catch { if (live) setFailed(true); }
    })();
    return () => { live = false; void loading?.destroy(); onPage(null); };
  }, [src, onPage]);
  useEffect(() => {
    if (!doc || !canvas.current) return;
    onPage({ n, of: doc.numPages });
    let task: ReturnType<Awaited<ReturnType<Pdf["getPage"]>>["render"]> | null = null;
    void doc.getPage(n).then((pg) => {
      const ratio = window.devicePixelRatio || 1;
      const view = pg.getViewport({ scale: (z.zoom / 100) * 1.25 });
      const c = canvas.current!;
      c.width = Math.floor(view.width * ratio);
      c.height = Math.floor(view.height * ratio);
      c.style.width = `${Math.floor(view.width)}px`;
      c.style.height = `${Math.floor(view.height)}px`;
      task = pg.render({ canvas: c, viewport: view, transform: ratio !== 1 ? [ratio, 0, 0, ratio, 0, 0] : undefined });
      task.promise.catch(() => {});
    });
    return () => task?.cancel();
  }, [doc, n, z.zoom, onPage]);
  if (failed) return <Center><p>{t("preview.failedTitle")}</p></Center>;
  if (!doc) return <Center><Spinner /></Center>;
  return (
    <>
      <div ref={box} className="min-h-0 flex-1 overflow-auto">
        <div className="flex min-h-full items-start justify-center p-8">
          <canvas ref={canvas} className="rounded-md bg-white shadow-dialog" aria-label={t("preview.page", { n, of: doc.numPages })} role="img" />
        </div>
      </div>
      <Controls>
        <IconButton icon="chevron-left" kind="dark" label={t("preview.previousPage")} disabled={n <= 1} onClick={() => setN(n - 1)} />
        <span className="min-w-56 px-4 text-center tabular-nums">{format.number(n)} / {format.number(doc.numPages)}</span>
        <IconButton icon="chevron-right" kind="dark" label={t("preview.nextPage")} disabled={n >= doc.numPages} onClick={() => setN(n + 1)} />
        <ZoomButtons z={z} full={fullScreen(box.current)} />
      </Controls>
    </>
  );
}

function InfoCard({ item, onClose }: { item: Item; onClose: () => void }) {
  const { t, format } = useI18n();
  const me = useMe();
  const [d, setD] = useState<Details | null>(null);
  const [access, setAccess] = useState<Access | null>(null);
  const [version, setVersion] = useState<number | null>(null);
  useEffect(() => {
    let live = true;
    api.get<Details>(`/items/${item.id}`).then((x) => live && setD(x), () => {});
    api.get<Access>(`/items/${item.id}/access`).then((x) => live && setAccess(x), () => {});
    api.get<{ items: Version[] }>(`/items/${item.id}/versions`).then((x) => live && setVersion(x.items.find((v) => v.current)?.n ?? null), () => {});
    return () => { live = false; };
  }, [item.id]);
  const top = topOf(d, me.id, t);
  const people = access ? [...(access.owner ? [access.owner] : []), ...access.grants.filter((g) => g.kind === "person")] : [];
  return (
    <aside aria-label={t("details.title")} className="absolute inset-x-12 bottom-12 z-10 rounded-2xl bg-surface p-24 text-text shadow-dialog md:inset-x-auto md:end-24 md:top-1/2 md:bottom-auto md:w-380 md:-translate-y-1/2">
      <div className="flex items-center justify-between">
        <h3 className="text-card">{t("details.title")}</h3>
        <IconButton icon="x" kind="ghost" label={t("details.close")} onClick={onClose} />
      </div>
      {!d ? <Spinner /> : (
        <DataList rows={[
          [t("details.owner"), d.owner.name || t("browser.formerMember")],
          [t("details.place"), <bdi key="p">{[top.label, ...d.path.map((p) => p.name)].join(", ")}</bdi>],
          [t("details.size"), format.bytes(d.size)],
          [t("preview.version"), version === null ? "" : format.number(version)],
        ]} />
      )}
      {access && (
        <div className="mt-16 border-t border-line pt-16">
          <h4 className="font-medium">{t("actions.whoHasAccess")}</h4>
          <div className="mt-10 flex -space-x-8 rtl:space-x-reverse">
            {people.slice(0, 8).map((g) => <span key={g.id} className={cx("rounded-pill ring-2 ring-surface")} title={g.name}><Avatar name={g.name || "?"} size={36} /></span>)}
          </div>
        </div>
      )}
    </aside>
  );
}
