// The meeting's pictures: a shared screen, one person large, or everyone in tiles. Only the videos on screen are asked
// for from the media server, each at the size it is shown at.

import { useEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Icon, IconButton, cx } from "@riwaq/ui";
import type { EngineState } from "../media/engine";
import type { Source } from "../media/transport";
import type { PeerView } from "../media/types";
import type { LocalMedia } from "../lib/devices";
import { arrange, columns, type Layout } from "../lib/layout";
import { useCompact, useMedia } from "../lib/media-query";
import { Video } from "./preview";

type Want = (peer: string, source: Source, size: { width: number; height: number } | null) => void;
type Tile = { id: string; name: string; initials?: string; peer?: PeerView; cam?: MediaStreamTrack | null; self?: boolean; speaking: boolean; muted: boolean };

export type StageProps = {
  s: EngineState; media: LocalMedia; mirror: boolean; screen: MediaStreamTrack | null; speakerId: string; watching?: boolean;
  layout?: Layout; perPage?: number; hideSelf?: boolean; pinned?: string; spotlight?: string;
  onPin?: (id: string) => void; want?: Want;
  /** Buttons that stay over a shared screen shown on the whole display. */
  controls?: ReactNode;
};

/** Whoever speaks now, kept for a moment so that a cough doesn't change the picture. */
function useSpeaker(speaking: Record<string, number>) {
  const [who, setWho] = useState<string>();
  const since = useRef(0);
  useEffect(() => {
    const [top, level] = Object.entries(speaking).reduce((a, b) => (b[1] > a[1] ? b : a), ["", 0.1]);
    if (!top || level <= 0.1) return;
    const now = Date.now();
    if (top === who) since.current = now;
    else if (now - since.current > 1500) { since.current = now; setWho(top); }
  }, [speaking, who]);
  return who;
}

/** Tells the media server the size a video is shown at, and that it isn't when it is scrolled away or gone. */
function useWanted(want: Want | undefined, id: string, source: Source, on: boolean) {
  const ref = useRef<HTMLDivElement>(null);
  const latest = useRef(want);
  latest.current = want;
  useEffect(() => {
    const el = ref.current;
    if (!el || !on) return;
    let seen = true, last = "";
    const tell = () => {
      const size = seen && el.clientWidth ? { width: el.clientWidth, height: el.clientHeight } : null;
      const key = JSON.stringify(size);
      if (key !== last) { last = key; latest.current?.(id, source, size); }
    };
    const r = new ResizeObserver(tell);
    const i = new IntersectionObserver((e) => { seen = e[e.length - 1]!.isIntersecting; tell(); });
    tell();
    r.observe(el);
    i.observe(el);
    return () => { r.disconnect(); i.disconnect(); latest.current?.(id, source, null); };
  }, [id, source, on]);
  return ref;
}

function useSize() {
  const ref = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ width: 16, height: 9 });
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const r = new ResizeObserver(() => setSize({ width: el.clientWidth, height: el.clientHeight }));
    r.observe(el);
    return () => r.disconnect();
  }, []);
  return [ref, size] as const;
}

export function Stage({ s, media, mirror, screen, speakerId, watching, layout = "auto", perPage = 16, hideSelf, pinned, spotlight, onPin, want, controls }: StageProps) {
  const { t } = useI18n();
  const compact = useCompact(), portrait = useMedia("(orientation: portrait)");
  const [page, setPage] = useState(0);
  const speaker = useSpeaker(s.speaking);
  const me = s.self?.id ?? "self";
  const seeing = s.watch !== "off";
  const tiles: Tile[] = useMemo(() => [
    // A picture is shown only while its owner's camera is on: what is left of a stopped one would stand still.
    ...s.peers.map((p) => ({ id: p.id, name: p.name, peer: p, cam: seeing && p.media.cam ? s.tracks[p.id]?.cam : null, speaking: (s.speaking[p.id] ?? 0) > 0.1, muted: !p.media.mic })),
    ...(watching ? [] : [{ id: me, name: t("room.you"), initials: s.self?.name, self: true, cam: media.camOn ? media.cam : null, speaking: false, muted: !media.micOn }]),
  ], [watching, seeing, me, s.self?.name, s.peers, s.tracks, s.speaking, media.cam, media.camOn, media.micOn, t]);

  const shared = seeing ? s.peers.find((p) => p.media.screen && s.tracks[p.id]?.screen) : undefined;
  const presenting = shared ? { id: shared.id, name: shared.name, track: s.tracks[shared.id]!.screen! } : screen ? { id: me, name: t("room.you"), track: screen } : null;
  const a = arrange(tiles.map((x) => ({ id: x.id, self: x.self, video: !!x.cam })), {
    layout, page, perPage: compact ? Math.min(perPage, 16) : presenting ? Math.min(perPage, 9) : perPage, presenting: !!presenting, pinned, spotlight, speaker, hideSelf,
  });
  const onlyScreen = compact && !portrait && !!presenting; // a phone turned on its side: the shared screen has it all
  const byId = new Map(tiles.map((x) => [x.id, x]));
  const shown = onlyScreen ? [] : [a.main, a.inset, ...a.rest].filter(Boolean) as string[];

  // Whoever isn't on this page of people isn't received either.
  const unseen = s.peers.map((p) => p.id).filter((id) => !shown.includes(id)).join(" ");
  const wantRef = useRef(want);
  wantRef.current = want;
  useEffect(() => { for (const id of unseen.split(" ")) if (id) wantRef.current?.(id, "cam", null); }, [unseen]);

  const view = (id: string, className: string, small?: boolean) => {
    const tile = byId.get(id);
    return tile && <TileView key={id} tile={tile} mirror={mirror} className={className} small={small} want={want} pinned={pinned === id} onPin={tile.self ? undefined : onPin} />;
  };
  const pager = a.pages > 1 && !onlyScreen && (
    <nav aria-label={t("room.pages")} className="flex shrink-0 items-center justify-center gap-12 text-small">
      <IconButton icon="chevron-left" label={t("room.prevPage")} kind="dark" className="rtl:-scale-x-100" disabled={a.page === 0} onClick={() => setPage(a.page - 1)} />
      <span role="status">{t("room.page", { page: a.page + 1, pages: a.pages, count: s.peers.length + (watching ? 0 : 1) })}</span>
      <IconButton icon="chevron-right" label={t("room.nextPage")} kind="dark" className="rtl:-scale-x-100" disabled={a.page === a.pages - 1} onClick={() => setPage(a.page + 1)} />
    </nav>
  );
  const large = a.main && (
    <div className="relative min-h-0 min-w-0 flex-1" data-pip="cam">
      {view(a.main, "size-full")}
      {a.inset && <div className={cx("absolute end-12 bottom-12 rounded-lg shadow-popover ring-2 ring-ink", compact && portrait ? "h-150 w-110" : "aspect-video w-[clamp(140px,17%,260px)]")}>{view(a.inset, "size-full", true)}</div>}
    </div>
  );

  return (
    <div className={cx("flex min-h-0 min-w-0 flex-1 gap-8", (compact && portrait) || (!presenting && a.side === "below") ? "flex-col" : "flex-row")}>
      {presenting && <Presentation key={presenting.id} by={presenting} mine={!shared} want={want} controls={controls} compact={compact && portrait} />}
      {large}
      {onlyScreen ? null : presenting || (a.main && a.side === "beside") ? (
        compact && portrait
          ? <>{a.rest.length > 0 && <div className="grid min-h-0 flex-1 auto-rows-[minmax(120px,1fr)] grid-cols-2 gap-8 overflow-y-auto">{a.rest.map((id) => view(id, "h-full", true))}</div>}{pager}</>
          : <div className="flex w-[min(260px,22%)] shrink-0 flex-col gap-8"><div className="flex min-h-0 flex-col gap-8 overflow-y-auto">{a.rest.map((id) => view(id, "aspect-video w-full shrink-0", true))}</div>{pager}</div>
      ) : a.main ? (
        a.rest.length > 0 && <div className="flex shrink-0 items-center justify-center gap-8">{a.rest.map((id) => view(id, compact ? "aspect-video min-w-0 flex-1 max-w-130" : "aspect-video min-w-0 flex-1 max-w-180", true))}{pager}</div>
      ) : (
        <>{compact && portrait ? <PhoneGrid n={a.rest.length}>{a.rest.map((id, i) => view(id, cx("h-full", a.rest.length > 2 && a.rest.length % 2 === 1 && i === a.rest.length - 1 && "col-span-2")))}</PhoneGrid>
          : <Grid n={a.rest.length}>{a.rest.map((id) => view(id, "aspect-video w-(--tile)", a.rest.length > 16))}</Grid>}{pager}</>
      )}
      {s.peers.map((p) => <Sound key={p.id} track={s.tracks[p.id]?.mic} speakerId={speakerId} />)}
    </div>
  );
}

/** 16:9 tiles as large as the stage lets them be, all of them in view. */
function Grid({ n, children }: { n: number; children: ReactNode }) {
  const [ref, { width, height }] = useSize();
  const cols = columns(n, width, height), rows = Math.ceil(n / cols);
  return (
    <div ref={ref} className="flex min-h-0 min-w-0 flex-1 items-center justify-center [container-type:size]">
      <div className="flex flex-wrap justify-center gap-8" style={{ "--tile": `calc(min((100cqw - ${(cols - 1) * 8}px) / ${cols}, (100cqh - ${(rows - 1) * 8}px) / ${rows} * 16 / 9) - 0.1px)`,
        maxWidth: `calc(var(--tile) * ${cols} + ${(cols - 1) * 8 + 1}px)` } as CSSProperties}>{children}</div>
    </div>
  );
}

/** On a phone, tall tiles in two columns: six fill the screen, more scroll. */
function PhoneGrid({ n, children }: { n: number; children: ReactNode }) {
  return <div className={cx("grid min-h-0 flex-1 gap-8 overflow-y-auto", n > 2 && "grid-cols-2", n > 6 ? "auto-rows-[calc((100%-16px)/3)]" : "auto-rows-[minmax(0,1fr)]")}>{children}</div>;
}

function Presentation({ by, mine, want, controls, compact }: { by: { id: string; name: string; track: MediaStreamTrack }; mine: boolean; want?: Want; controls?: ReactNode; compact: boolean }) {
  const { t } = useI18n();
  const ref = useWanted(want, by.id, "screen", !mine);
  const [full, setFull] = useState(false);
  useEffect(() => {
    const f = () => setFull(!!ref.current && document.fullscreenElement === ref.current);
    document.addEventListener("fullscreenchange", f);
    return () => document.removeEventListener("fullscreenchange", f);
  }, [ref]);
  const label = t(full ? "room.exitFull" : "room.presentationFull");
  return (
    <figure className={cx("flex min-w-0 flex-col gap-8", compact ? "shrink-0" : "min-h-0 flex-1")}>
      <div ref={ref} data-pip="screen" className={cx("relative overflow-hidden rounded-lg bg-black", compact ? "aspect-video w-full" : "min-h-0 flex-1")}>
        <Video track={by.track} fit="contain" />
        {!compact && !full && <figcaption className="absolute start-12 bottom-12 rounded-pill bg-ink/70 px-10 py-4 text-caption"><bdi>{mine ? t("room.youPresent") : t("room.presenting", { name: by.name })}</bdi></figcaption>}
        {full ? (
          <div className="absolute inset-x-0 bottom-20 flex justify-center">
            <div className="flex items-center gap-8 rounded-pill bg-ink/75 p-8">
              {controls}
              <button type="button" aria-label={label} title={label} onClick={() => void document.exitFullscreen()} className="flex size-44 items-center justify-center rounded-pill bg-ink-2 hover:bg-ink-3"><Icon name="minimize-2" size={18} /></button>
            </div>
          </div>
        ) : document.fullscreenEnabled && (
          <button type="button" aria-label={label} title={label} onClick={() => void ref.current?.requestFullscreen().catch(() => {})}
            className="absolute end-12 bottom-12 flex size-36 items-center justify-center rounded-pill bg-ink/70 hover:bg-ink"><Icon name="maximize-2" size={16} /></button>
        )}
      </div>
      {compact && <figcaption className="flex items-center gap-8 px-8 text-small"><Icon name="monitor-up" size={16} className="shrink-0" /><bdi>{mine ? t("room.youPresent") : t("room.presentingTurn", { name: by.name })}</bdi></figcaption>}
    </figure>
  );
}

function TileView({ tile, mirror, className, small, want, pinned, onPin }: { tile: Tile; mirror: boolean; className?: string; small?: boolean; want?: Want; pinned?: boolean; onPin?: (id: string) => void }) {
  const { t } = useI18n();
  const ref = useWanted(want, tile.id, "cam", !!tile.peer);
  const { away, quality, role, guest, hand } = tile.peer ?? {};
  const weak = quality === "poor" || quality === "lost";
  const pin = t(pinned ? "room.unpin" : "room.pin", { name: tile.name });
  return (
    <div ref={ref} data-tile={tile.self ? "self" : tile.id} className={cx("group relative overflow-hidden rounded-lg bg-ink-2", className)}>
      {tile.cam ? <Video track={tile.cam} mirror={tile.self && mirror} /> : (
        <div className="flex size-full items-center justify-center"><Avatar name={tile.initials || tile.name} size={small ? 48 : 72} /></div>
      )}
      {tile.speaking && <span aria-hidden className="pointer-events-none absolute inset-0 rounded-lg ring-2 ring-lav-deep ring-inset" />}
      <span className="absolute start-6 bottom-6 flex max-w-[calc(100%-12px)] items-center gap-6 rounded-pill bg-ink/70 px-10 py-4 text-caption">
        {tile.muted && <Icon name="mic-off" size={14} label={t("room.micOff")} className="shrink-0 text-bad-dot" />}
        <bdi className="truncate">{tile.name}</bdi>
        {role === "host" || role === "cohost" ? <Icon name="crown" size={12} label={t(`room.role_${role}`)} className="shrink-0" /> : null}
        {guest && !small && <span className="shrink-0 text-on-dark-muted">{t("room.guestTag")}</span>}
      </span>
      {onPin && (
        <button type="button" aria-label={pin} title={pin} aria-pressed={!!pinned} onClick={() => onPin(pinned ? "" : tile.id)}
          className={cx("absolute start-8 top-8 flex size-32 items-center justify-center rounded-pill bg-ink/70 hover:bg-ink focus-visible:opacity-100", !pinned && "opacity-0 group-hover:opacity-100 [@media(hover:none)]:hidden")}>
          <Icon name={pinned ? "pin-off" : "pin"} size={16} />
        </button>
      )}
      <span className="absolute end-8 top-8 flex items-center gap-6">
        {hand ? <span className="flex size-26 items-center justify-center rounded-pill bg-lav text-ink"><Icon name="hand" size={14} label={t("collab.handRaised")} /></span> : null}
        {(away || weak) && (
          <span className="flex items-center gap-6 rounded-pill bg-warn-bg px-10 py-4 text-caption text-warn">
            <Icon name={away ? "wifi-off" : "signal-low"} size={14} label={small ? t(away ? "room.away" : "room.weakTag") : undefined} />{!small && t(away ? "room.away" : "room.weakTag")}
          </span>
        )}
      </span>
    </div>
  );
}

/** Someone's sound, played through the chosen speaker where the browser allows choosing one. */
function Sound({ track, speakerId }: { track?: MediaStreamTrack | null; speakerId: string }) {
  const ref = useRef<HTMLAudioElement>(null);
  useEffect(() => {
    const a = ref.current;
    if (!a) return;
    a.srcObject = track ? new MediaStream([track]) : null;
    if (track) void a.play().catch(() => {});
  }, [track]);
  useEffect(() => {
    const a = ref.current as (HTMLAudioElement & { setSinkId?: (id: string) => Promise<void> }) | null;
    if (a?.setSinkId && speakerId) void a.setSinkId(speakerId).catch(() => {});
  }, [speakerId]);
  return <audio ref={ref} autoPlay />;
}

/** The video to keep on top of other windows: the shared screen, or the person shown large, or the first with a picture. */
export function floatingVideo(): HTMLVideoElement | null {
  for (const q of ['[data-pip="screen"] video', '[data-pip="cam"] [data-tile]:not([data-tile="self"]) video', '[data-tile]:not([data-tile="self"]) video']) {
    const v = document.querySelector<HTMLVideoElement>(q);
    if (v?.readyState) return v;
  }
  return null;
}
