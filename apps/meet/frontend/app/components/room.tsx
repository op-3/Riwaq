// The meeting: everyone's video and sound, one's own controls, the people and the meeting's details. The media
// engine (../media) decides how media travels; this page shows what it has and sends what the person does.

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Button, Dialog, Icon, IconButton, Menu, cx, useToast, type IconName } from "@riwaq/ui";
import { Engine, type EngineState } from "../media/engine";
import type { PeerView, ServerMessage } from "../media/types";
import { door as doorApi, doorURL, liveURL, type Door } from "../lib/api";
import type { LocalMedia } from "../lib/devices";
import { DeviceDialog, Preview, Video } from "./preview";

type Waiting = { id: string; name: string; guest: boolean; reason: "room" | "host"; since: number };

// Reasons the meeting ended for this person that the page shows as such (the rest: they left).
const OVER = new Set(["removed", "denied", "locked", "full", "ended", "meeting_ended", "ended_by_host", "ended_by_admin", "time_limit", "cancelled"]);

type Props = {
  door: Door;
  media: LocalMedia;
  /** One's own camera shown as a mirror shows it (others always see it the right way round). */
  mirror: boolean;
  toggle: (k: "mic" | "cam") => Promise<MediaStreamTrack | null>;
  choose: (k: "mic" | "cam" | "speaker", id: string) => unknown;
  onLeave: (why: string) => void;
};

export default function Room({ door, media, mirror, toggle, choose, onLeave }: Props) {
  const { t } = useI18n();
  const toast = useToast();
  const [s, setS] = useState<EngineState | null>(null);
  const [lobby, setLobby] = useState<Waiting[]>([]);
  const [locked, setLocked] = useState(false);
  const [panel, setPanel] = useState<"people" | "info" | null>(null);
  const [screen, setScreen] = useState<MediaStreamTrack | null>(null);
  const [devicesOpen, setDevicesOpen] = useState(false);
  const [ending, setEnding] = useState(false);
  const [notice, setNotice] = useState<{ until: number } | null>(null);
  const engine = useRef<Engine | null>(null);

  const onMessage = useCallback((m: ServerMessage) => {
    switch (m.t) {
      case "lobby": setLobby((m.x as Waiting[] | null) ?? []); return;
      case "locked": setLocked(Boolean(m.x)); return;
      case "notice": if (m.reason === "time_limit_soon") setNotice({ until: Number(m.x) }); return;
      case "refused":
        if (m.reason === "full") toast({ tone: "bad", text: t("room.fullCantAdmit") });
        else if (m.reason === "not_host") toast({ tone: "bad", text: t("errors.forbidden") });
    }
  }, [t, toast]);

  // One engine for the whole visit; the page's own camera and microphone go to it as they change.
  useEffect(() => {
    const e = new Engine({
      ticket: async () => liveURL((await doorApi.post<{ ticket: string }>(`/${door.code}/ticket`)).ticket),
      onChange: setS,
      onMessage,
      probeUrl: `${doorURL(door.code)}/probe`,
    });
    engine.current = e;
    e.start();
    return () => { e.leave(); engine.current = null; };
  }, [door.code, onMessage]);

  useEffect(() => { void engine.current?.setLocal("mic", media.micOn ? media.mic : null); }, [media.mic, media.micOn]);
  useEffect(() => { void engine.current?.setLocal("cam", media.camOn ? media.cam : null); }, [media.cam, media.camOn]);
  useEffect(() => { void engine.current?.setLocal("screen", screen); }, [screen]);

  // The meeting is over for this person: the page says why.
  useEffect(() => {
    if (s && (s.status === "ended" || s.status === "failed")) {
      screen?.stop();
      onLeave(s.reason && OVER.has(s.reason) ? s.reason : s.status === "failed" ? "connection_lost" : "left");
    }
  }, [s, screen, onLeave]);

  const share = async () => {
    if (screen) { screen.stop(); return setScreen(null); }
    try {
      const st = await navigator.mediaDevices.getDisplayMedia({ video: { frameRate: { ideal: 15, max: 30 } }, audio: false });
      const track = st.getVideoTracks()[0]!;
      track.addEventListener("ended", () => setScreen(null)); // the browser's own Stop sharing
      setScreen(track);
    } catch {
      /* the person chose nothing */
    }
  };

  const leave = () => { screen?.stop(); engine.current?.leave(); };
  const send = (m: object) => engine.current?.send(m);

  if (!s || s.status === "connecting") return <Dark><p className="text-body">{t("room.joining")}</p></Dark>;
  if (s.status === "waiting")
    return (
      <WaitingScreen door={door} mirror={mirror} reason={s.reason === "host" ? "host" : "room"} media={media} onToggle={(k) => void toggle(k)}
        onDevices={() => setDevicesOpen(true)} onCancel={leave} devicesOpen={devicesOpen} closeDevices={() => setDevicesOpen(false)} choose={choose} />
    );

  const self = s.self;
  const runs = self?.role === "host" || self?.role === "cohost";
  return (
    <div className="flex h-dvh flex-col bg-ink text-on-dark">
      <TopBar door={door} s={s} locked={locked} />
      <Banners s={s} notice={notice} />
      <div className="flex min-h-0 flex-1 gap-12 px-12">
        <Stage s={s} media={media} mirror={mirror} screen={screen} speakerId={media.speakerId} />
        {panel === "people" && <PeoplePanel s={s} lobby={lobby} runs={runs} locked={locked} send={send} onClose={() => setPanel(null)} />}
        {panel === "info" && <InfoPanel door={door} s={s} onClose={() => setPanel(null)} />}
      </div>
      <Toolbar door={door} media={media} screen={!!screen} runs={runs} panel={panel} people={s.peers.length + 1} waiting={runs ? lobby.length : 0}
        onMic={() => void toggle("mic")} onCam={() => void toggle("cam")} onShare={() => void share()} onDevices={() => setDevicesOpen(true)}
        onPanel={(p) => setPanel((x) => (x === p ? null : p))} onLeave={leave} onEnd={() => setEnding(true)} />
      {devicesOpen && <DeviceDialog media={media} choose={choose} onClose={() => setDevicesOpen(false)} />}
      {ending && (
        <Dialog width={440} tone="bad" icon="phone-off" title={t("room.endTitle")} description={t("room.endHint")} onClose={() => setEnding(false)}
          onSubmit={() => { setEnding(false); send({ t: "end" }); }}
          footer={<><Button kind="secondary" onClick={() => setEnding(false)}>{t("room.cancel")}</Button><Button type="submit" kind="danger">{t("room.endForEveryone")}</Button></>} />
      )}
    </div>
  );
}

function Dark({ children }: { children: React.ReactNode }) {
  return <div className="flex min-h-dvh flex-col items-center justify-center gap-12 bg-ink text-on-dark">{children}</div>;
}

/** Asking to join, or waiting for a host to arrive: one's own preview stays, nothing is sent. */
function WaitingScreen({ door, mirror, reason, media, onToggle, onDevices, onCancel, devicesOpen, closeDevices, choose }: {
  door: Door; mirror: boolean; reason: "room" | "host"; media: LocalMedia; onToggle: (k: "mic" | "cam") => void; onDevices: () => void; onCancel: () => void;
  devicesOpen: boolean; closeDevices: () => void; choose: Props["choose"];
}) {
  const { t } = useI18n();
  const [since] = useState(() => Date.now());
  const [now, setNow] = useState(since);
  useEffect(() => { const i = setInterval(() => setNow(Date.now()), 15_000); return () => clearInterval(i); }, []);
  const minutes = Math.floor((now - since) / 60000);
  return (
    <div className="flex min-h-dvh flex-col items-center justify-center gap-16 bg-canvas px-16 text-center">
      <span className="flex size-64 items-center justify-center rounded-lg bg-lav-soft text-violet"><Icon name={reason === "host" ? "hourglass" : "door-open"} size={28} /></span>
      <h1 className="text-page">{t(reason === "host" ? "room.waitingHost" : "room.asking")}</h1>
      <p className="max-w-420 text-body text-muted">{t(reason === "host" ? "room.waitingHostHint" : "room.askingHint")}</p>
      <Preview compact label={door.name ?? ""} media={media} mirror={mirror} onToggle={onToggle} onDevices={onDevices} />
      <p role="status" className="flex items-center gap-8 text-small text-muted"><Icon name="loader-circle" size={16} className="animate-spin text-violet" />
        {minutes < 1 ? t("room.waitingJustNow") : t("room.waitingFor", { count: minutes })}</p>
      <Button kind="secondary" onClick={onCancel}>{t(reason === "host" ? "room.leaveWaiting" : "room.cancelRequest")}</Button>
      {devicesOpen && <DeviceDialog media={media} choose={choose} onClose={closeDevices} />}
    </div>
  );
}

function TopBar({ door, s, locked }: { door: Door; s: EngineState; locked: boolean }) {
  const { t } = useI18n();
  const [now, setNow] = useState(Date.now());
  useEffect(() => { const i = setInterval(() => setNow(Date.now()), 1000); return () => clearInterval(i); }, []);
  const first = Math.min(s.self?.joined ?? now, ...s.peers.map((p) => p.joined || now));
  const secs = Math.max(0, Math.floor((now - first) / 1000));
  const hms = [Math.floor(secs / 3600), Math.floor(secs / 60) % 60, secs % 60].map((n) => String(n).padStart(2, "0")).join(":");
  return (
    <header className="flex h-56 shrink-0 items-center justify-between px-24 text-small">
      <div className="flex items-center gap-16">
        {(door.e2ee || s.mode?.e2ee) && <span className="flex items-center gap-6"><Icon name="shield-check" size={16} />{t("room.encrypted")}</span>}
        {locked && <span className="flex items-center gap-6"><Icon name="lock" size={16} />{t("room.locked")}</span>}
      </div>
      <span className="flex items-center gap-6" dir="ltr"><Icon name="clock" size={16} /><span aria-label={t("room.elapsed")}>{hms}</span></span>
    </header>
  );
}

/** What the connection is doing, said only when it matters. */
function Banners({ s, notice }: { s: EngineState; notice: { until: number } | null }) {
  const { t } = useI18n();
  let text = "", tone: "warn" | "info" = "info", icon: IconName = "loader-circle";
  if (s.status === "reconnecting") { text = t("room.reconnecting"); tone = "warn"; icon = "wifi-off"; }
  else if (s.status === "switching") text = t("room.switching");
  else if (s.quality.level === "poor" || s.quality.level === "lost") { text = t(`room.weak_${s.quality.cause || "local"}`); tone = "warn"; icon = "signal-low"; }
  else if (notice && notice.until > Date.now()) { text = t("room.timeLimitSoon", { count: Math.max(1, Math.round((notice.until - Date.now()) / 60000)) }); tone = "warn"; icon = "hourglass"; }
  if (!text) return null;
  return (
    <div role="status" className="flex justify-center px-12 pb-8">
      <span className={cx("flex items-center gap-8 rounded-pill px-16 py-8 text-small", tone === "warn" ? "bg-warn-bg text-warn" : "bg-ink-2 text-on-dark")}>
        <Icon name={icon} size={16} className={icon === "loader-circle" ? "animate-spin" : undefined} />{text}
      </span>
    </div>
  );
}

type Tile = { id: string; name: string; peer?: PeerView; cam?: MediaStreamTrack | null; self?: boolean; speaking?: number };

/** Everyone's video: a presentation fills the stage when someone shares a screen, with people beside it. */
function Stage({ s, media, mirror, screen, speakerId }: { s: EngineState; media: LocalMedia; mirror: boolean; screen: MediaStreamTrack | null; speakerId: string }) {
  const { t } = useI18n();
  const tiles: Tile[] = useMemo(() => [
    ...s.peers.map((p) => ({ id: p.id, name: p.name, peer: p, cam: s.tracks[p.id]?.cam, speaking: s.speaking[p.id] })),
    { id: "self", name: t("room.you"), self: true, cam: media.camOn ? media.cam : null, speaking: 0 },
  ], [s.peers, s.tracks, s.speaking, media.cam, media.camOn, t]);
  const shared = s.peers.find((p) => s.tracks[p.id]?.screen);
  const presenting = shared ? { name: shared.name, track: s.tracks[shared.id]!.screen! } : screen ? { name: t("room.you"), track: screen } : null;
  const n = tiles.length;
  const cols = n <= 1 ? 1 : n <= 4 ? 2 : n <= 9 ? 3 : 4;
  return (
    <div className="flex min-w-0 flex-1 gap-12">
      {presenting && (
        <figure className="relative min-w-0 flex-[3] overflow-hidden rounded-lg bg-black">
          <Video track={presenting.track} fit="contain" />
          <figcaption className="absolute start-12 bottom-12 rounded-pill bg-ink/70 px-10 py-4 text-caption"><bdi>{t("room.presenting", { name: presenting.name })}</bdi></figcaption>
        </figure>
      )}
      <div className={cx("grid min-w-0 flex-1 content-center gap-8", presenting && "max-w-320 grid-cols-1 content-start overflow-y-auto")}
        style={presenting ? undefined : { gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))` }}>
        {tiles.map((tile) => <TileView key={tile.id} tile={tile} mirror={mirror} />)}
      </div>
      {s.peers.map((p) => <Sound key={p.id} track={s.tracks[p.id]?.mic} speakerId={speakerId} />)}
    </div>
  );
}

function TileView({ tile, mirror }: { tile: Tile; mirror: boolean }) {
  const { t } = useI18n();
  const muted = tile.peer ? !tile.peer.media.mic : false;
  const away = tile.peer?.away;
  const weak = tile.peer?.quality === "poor" || tile.peer?.quality === "lost";
  return (
    <div className={cx("relative aspect-video overflow-hidden rounded-lg bg-ink-2", (tile.speaking ?? 0) > 0.1 && "ring-2 ring-lav-deep")}>
      {tile.cam ? <Video track={tile.cam} mirror={tile.self && mirror} /> : (
        <div className="flex size-full items-center justify-center"><Avatar name={tile.peer?.name ?? tile.name} size={72} /></div>
      )}
      <span className="absolute start-8 bottom-8 flex max-w-[80%] items-center gap-6 rounded-pill bg-ink/70 px-10 py-4 text-caption">
        {muted && <Icon name="mic-off" size={14} label={t("room.micOff")} className="text-bad-dot" />}
        <bdi className="truncate">{tile.name}</bdi>
        {tile.peer?.role === "host" || tile.peer?.role === "cohost" ? <Icon name="crown" size={12} label={t(`room.role_${tile.peer.role}`)} /> : null}
        {tile.peer?.guest && <span className="text-on-dark-muted">{t("room.guestTag")}</span>}
      </span>
      {(away || weak) && (
        <span className="absolute end-8 top-8 flex items-center gap-6 rounded-pill bg-warn-bg px-10 py-4 text-caption text-warn">
          <Icon name={away ? "wifi-off" : "signal-low"} size={14} />{t(away ? "room.away" : "room.weakTag")}
        </span>
      )}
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

function Toolbar({ door, media, screen, runs, panel, people, waiting, onMic, onCam, onShare, onDevices, onPanel, onLeave, onEnd }: {
  door: Door; media: LocalMedia; screen: boolean; runs: boolean; panel: string | null; people: number; waiting: number;
  onMic: () => void; onCam: () => void; onShare: () => void; onDevices: () => void; onPanel: (p: "people" | "info") => void; onLeave: () => void; onEnd: () => void;
}) {
  const { t, lang } = useI18n();
  const [now, setNow] = useState(new Date());
  useEffect(() => { const i = setInterval(() => setNow(new Date()), 30_000); return () => clearInterval(i); }, []);
  const mayShare = runs || door.settings.share !== "hosts";
  const round = (on: boolean, danger?: boolean) => cx("flex h-48 items-center justify-center gap-6 rounded-pill px-16", on ? "bg-ink-2 hover:bg-ink-3" : danger ? "bg-bad hover:bg-bad-dot" : "bg-lav text-text");
  return (
    <footer className="grid shrink-0 grid-cols-[1fr_auto_1fr] items-center gap-12 px-16 py-16">
      <div className="hidden min-w-0 items-center gap-10 text-small md:flex">
        <span dir="ltr">{new Intl.DateTimeFormat(lang === "ar" ? "ar-u-nu-latn" : "en-GB", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).format(now)}</span>
        <span className="h-16 border-s border-on-dark-muted" aria-hidden />
        <bdi className="truncate">{door.title}</bdi>
      </div>
      <div className="col-start-2 flex items-center gap-10">
        <button type="button" aria-pressed={media.micOn} onClick={onMic} className={round(media.micOn, true)} aria-label={media.micOn ? t("devices.micOff") : t("devices.micOn")} title={media.micOn ? t("devices.micOff") : t("devices.micOn")}>
          <Icon name={media.micOn ? "mic" : "mic-off"} size={20} />
        </button>
        <button type="button" aria-pressed={media.camOn} onClick={onCam} className={round(media.camOn, true)} aria-label={media.camOn ? t("devices.turnCamOff") : t("devices.turnCamOn")} title={media.camOn ? t("devices.turnCamOff") : t("devices.turnCamOn")}>
          <Icon name={media.camOn ? "video" : "video-off"} size={20} />
        </button>
        {mayShare && typeof navigator !== "undefined" && "getDisplayMedia" in (navigator.mediaDevices ?? {}) && (
          <button type="button" aria-pressed={screen} onClick={onShare} className={cx(round(!screen), screen && "bg-lav text-text")} aria-label={screen ? t("room.stopShare") : t("room.share")} title={screen ? t("room.stopShare") : t("room.share")}>
            <Icon name="monitor-up" size={20} />
          </button>
        )}
        <Menu label={t("room.more")} className="min-w-240" triggerClassName={round(true)} trigger={<Icon name="ellipsis-vertical" size={20} />}
          items={[{ label: t("devices.settings"), icon: "settings", onSelect: onDevices }]} />
        {runs ? (
          <Menu label={t("room.leave")} className="min-w-260" triggerClassName="flex h-48 items-center gap-8 rounded-pill bg-bad px-20 text-small font-medium hover:bg-bad-dot"
            trigger={<><Icon name="phone-off" size={20} />{t("room.leave")}</>}
            items={[
              { label: t("room.leaveOnly"), icon: "log-out", onSelect: onLeave },
              { label: t("room.endForEveryone"), icon: "phone-off", onSelect: onEnd },
            ]} />
        ) : (
          <button type="button" onClick={onLeave} className="flex h-48 items-center gap-8 rounded-pill bg-bad px-20 text-small font-medium hover:bg-bad-dot">
            <Icon name="phone-off" size={20} />{t("room.leave")}
          </button>
        )}
      </div>
      <div className="flex items-center justify-end gap-4">
        <IconButton icon="info" label={t("room.info")} kind="ghost" onClick={() => onPanel("info")} className={cx("text-on-dark", panel === "info" && "bg-ink-2")} />
        <span className="relative">
          <IconButton icon="users" label={t("room.people")} kind="ghost" onClick={() => onPanel("people")} className={cx("text-on-dark", panel === "people" && "bg-ink-2")} />
          <span className={cx("pointer-events-none absolute -end-2 -top-2 min-w-18 rounded-pill px-4 text-center text-caption", waiting ? "bg-warn-dot text-ink" : "bg-lav text-ink")}>{waiting || people}</span>
        </span>
      </div>
    </footer>
  );
}

function Side({ title, onClose, children }: { title: string; onClose: () => void; children: React.ReactNode }) {
  const { t } = useI18n();
  return (
    <aside aria-label={title} className="flex w-360 shrink-0 flex-col overflow-hidden rounded-lg bg-surface text-text">
      <header className="flex items-center justify-between px-20 pt-16 pb-8">
        <h2 className="text-card">{title}</h2>
        <IconButton icon="x" label={t("ui.close")} kind="ghost" size={32} onClick={onClose} />
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto px-20 pb-20">{children}</div>
    </aside>
  );
}

function PeoplePanel({ s, lobby, runs, locked, send, onClose }: { s: EngineState; lobby: Waiting[]; runs: boolean; locked: boolean; send: (m: object) => void; onClose: () => void }) {
  const { t } = useI18n();
  const people = [...(s.self ? [s.self] : []), ...s.peers];
  const selfIsHost = s.self?.role === "host";
  return (
    <Side title={t("room.peopleCount", { count: people.length })} onClose={onClose}>
      {runs && (
        <label className="mb-16 flex items-center justify-between gap-12 rounded-md bg-canvas px-14 py-10 text-small">
          <span className="flex items-center gap-8"><Icon name={locked ? "lock" : "lock-open"} size={16} />{t("room.lockMeeting")}</span>
          <input type="checkbox" role="switch" checked={locked} onChange={(e) => send({ t: "lock", on: e.target.checked })} className="size-18 accent-ink" />
        </label>
      )}
      {runs && lobby.length > 0 && (
        <section aria-labelledby="waiting-head" className="mb-16">
          <div className="mb-8 flex items-center justify-between">
            <h3 id="waiting-head" className="text-small font-medium">{t("room.waitingCount", { count: lobby.length })}</h3>
            {lobby.length > 1 && <Button kind="secondary" onClick={() => send({ t: "admit_all" })}>{t("room.admitAll")}</Button>}
          </div>
          <ul className="flex flex-col gap-8">
            {lobby.map((w) => (
              <li key={w.id} className="flex items-center gap-10">
                <Avatar name={w.name} size={32} />
                <span className="min-w-0 flex-1 truncate text-small"><bdi>{w.name}</bdi>{w.guest && <span className="text-muted"> · {t("room.guestTag")}</span>}</span>
                {w.reason === "room" && <>
                  <Button kind="ghost" onClick={() => send({ t: "deny", id: w.id })}>{t("room.deny")}</Button>
                  <Button onClick={() => send({ t: "admit", id: w.id })}>{t("room.admit")}</Button>
                </>}
              </li>
            ))}
          </ul>
        </section>
      )}
      <ul className="flex flex-col gap-4">
        {people.map((p) => {
          const self = p.id === s.self?.id;
          const canActOn = runs && !self && !(p.role === "host" && !selfIsHost);
          return (
            <li key={p.id} className="flex items-center gap-10 py-6">
              <Avatar name={p.name} size={32} />
              <div className="min-w-0 flex-1">
                <p className="truncate text-small"><bdi>{p.name}</bdi>{self && <span className="text-muted"> ({t("room.you")})</span>}</p>
                {(p.role === "host" || p.role === "cohost" || p.guest) && <p className="text-caption text-muted">{p.guest ? t("room.guestTag") : t(`room.role_${p.role}`)}</p>}
              </div>
              <Icon name={p.media.mic ? "mic" : "mic-off"} size={16} label={p.media.mic ? t("room.micOn") : t("room.micOff")} className={p.media.mic ? "" : "text-bad"} />
              {canActOn && (
                <Menu label={t("room.actionsFor", { name: p.name })} className="min-w-220" triggerClassName="flex size-32 items-center justify-center rounded-pill hover:bg-subtle"
                  trigger={<Icon name="ellipsis-vertical" size={16} />}
                  items={[
                    ...(!p.guest && p.role === "member" ? [{ label: t("room.makeCohost"), icon: "crown" as IconName, onSelect: () => send({ t: "role", id: p.id, value: "cohost" }) }] : []),
                    ...(p.role === "cohost" ? [{ label: t("room.removeCohost"), icon: "user-round" as IconName, onSelect: () => send({ t: "role", id: p.id, value: "member" }) }] : []),
                    { label: t("room.remove"), icon: "user-x" as IconName, onSelect: () => send({ t: "remove", id: p.id }) },
                  ]} />
              )}
            </li>
          );
        })}
      </ul>
    </Side>
  );
}

function InfoPanel({ door, s, onClose }: { door: Door; s: EngineState; onClose: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const link = `${location.origin}${import.meta.env.BASE_URL}${door.code}`;
  const copy = async () => {
    try { await navigator.clipboard.writeText(link); toast({ tone: "ok", text: t("meeting.copied") }); } catch { /* the link is on screen to copy by hand */ }
  };
  const mode = s.mode?.mode;
  return (
    <Side title={t("room.info")} onClose={onClose}>
      <h3 className="text-body font-medium"><bdi>{door.title}</bdi></h3>
      <dl className="mt-12 flex flex-col gap-12 text-small">
        <div><dt className="text-muted">{t("room.link")}</dt><dd className="mt-4 break-all" dir="ltr">{link}</dd></div>
        <div><dt className="text-muted">{t("room.code")}</dt><dd className="mt-4" dir="ltr">{door.code.replaceAll("-", " ")}</dd></div>
        <div><dt className="text-muted">{t("room.connection")}</dt><dd className="mt-4">{mode ? t(`room.mode_${mode}`) : t("room.mode_none")}</dd></div>
        {(door.e2ee || s.mode?.e2ee) && <div className="flex items-center gap-8"><Icon name="shield-check" size={16} />{t("room.encryptedHint")}</div>}
      </dl>
      <Button kind="secondary" icon="copy" className="mt-16" onClick={() => void copy()}>{t("meeting.copy")}</Button>
    </Side>
  );
}
