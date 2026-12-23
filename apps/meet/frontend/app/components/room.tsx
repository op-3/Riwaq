// The meeting: everyone's video and sound, one's own controls, the people and the meeting's details. The media
// engine (../media) decides how media travels; this page shows what it has and sends what the person does.

import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Button, Dialog, Icon, IconButton, Menu, cx, useToast, type IconName } from "@riwaq/ui";
import { Engine, type EngineState } from "../media/engine";
import type { Watch } from "../media/limits";
import type { PeerView, ServerMessage } from "../media/types";
import { api, door as doorApi, doorURL, liveURL, type Door, type Preferences } from "../lib/api";
import type { Backdrop } from "../lib/background";
import type { LocalMedia } from "../lib/devices";
import { TILES, type Layout } from "../lib/layout";
import { useCompact } from "../lib/media-query";
import { BackgroundDialog, canReplace } from "./background";
import { AnnouncementCard, AssignBoard, BreakoutPanel, BreakoutPill, CreateBreakouts, InBreakout, RoomsOpen, roomName, type Announcement, type Breakouts, type Plan } from "./breakout";
import { ChatPanel, FloatingReactions, HostControls, PollsPanel, ReactionBar, useCollab } from "./collab";
import { ConnectionPanel, LayoutDialog, ShortcutsDialog, shortcut } from "./details";
import { DeviceDialog, Preview } from "./preview";
import { Stage, floatingVideo } from "./stage";
import { WatchedCard, WatchedPill, type Watched } from "./watching";
import { RecordedNotice, RecordingPill, RecordingProblem, StartRecording, StopRecording, isProblem, mayRecord, type RecordingState } from "./recording";
import { CaptionBar, CaptionSettings, CaptionsChip, CaptionsWarning, noCaptions, useCaptionLines, useCaptionLook, useSpeech, type CaptionsState } from "./captions";

type Waiting = { id: string; name: string; guest: boolean; reason: "room" | "host"; since: number };
type Panel = "people" | "info" | "chat" | "polls" | "host" | "breakouts" | "connection";

// Reasons the meeting ended for this person that the page shows as such (the rest: they left).
const OVER = new Set(["removed", "denied", "locked", "full", "ended", "meeting_ended", "ended_by_host", "ended_by_admin", "time_limit", "cancelled", "no_e2ee", "encryption_failed", "no_access", "signed_out"]);

type Props = {
  door: Door;
  media: LocalMedia;
  /** One's own camera shown as a mirror shows it (others always see it the right way round). */
  mirror: boolean;
  toggle: (k: "mic" | "cam") => Promise<MediaStreamTrack | null>;
  choose: (k: "mic" | "cam" | "speaker", id: string) => unknown;
  setBackdrop: (b: Backdrop) => unknown;
  prefs: Preferences | null;
  onLeave: (why: string) => void;
};

const keptTiles = () => { const n = Number(localStorage.getItem("riwaq.meet.tiles")); return (TILES as readonly number[]).includes(n) ? n : 16; };

export default function Room({ door, media, mirror, toggle, choose, setBackdrop, prefs, onLeave }: Props) {
  const { t } = useI18n();
  const toast = useToast();
  const [s, setS] = useState<EngineState | null>(null);
  const [lobby, setLobby] = useState<Waiting[]>([]);
  const [locked, setLocked] = useState(false);
  const [panel, setPanel] = useState<Panel | null>(null);
  const [reacting, setReacting] = useState(false);
  // A host asked this person to turn their microphone on: who, until they answer.
  const [asked, setAsked] = useState<string | null>(null);
  const [mayUnmute, setMayUnmute] = useState(false);
  const [screen, setScreen] = useState<MediaStreamTrack | null>(null);
  const [devicesOpen, setDevicesOpen] = useState(false);
  const [ending, setEnding] = useState(false);
  const [leaving, setLeaving] = useState(false);
  const [more, setMore] = useState(false);
  const compact = useCompact();
  // How this person sees the meeting: theirs alone, except the spotlight, which a host sets for everyone.
  const [layout, setLayout] = useState<Layout>(prefs?.layout ?? "auto");
  const [perPage, setPerPage] = useState(keptTiles);
  const [pinned, setPinned] = useState("");
  const [view, setView] = useState<"layout" | "background" | "keys" | null>(null);
  const [notice, setNotice] = useState<{ until: number; closing: boolean } | null>(null);
  const engine = useRef<Engine | null>(null);
  // Breakout rooms: where this page is (0: the meeting's main room), the rooms, and one's own room.
  const [where, setWhere] = useState(0);
  const [bo, setBo] = useState<Breakouts | null>(null);
  const [mine, setMine] = useState(0);
  const [creating, setCreating] = useState(false);
  const [assigning, setAssigning] = useState<{ count: number; minutes: number; canReturn: boolean } | null>(null);
  const [announcement, setAnnouncement] = useState<Announcement | null>(null);
  // How the current connection ends when the page changes rooms, and a ticket already in hand for the next one.
  const exit = useRef<{ move?: number; back?: boolean } | null>(null);
  const pending = useRef<string | null>(null);
  // Recording: the room's, the dialog open, the notice to show, a problem to say, and whether this page asked for it.
  const [rec, setRec] = useState<RecordingState>({ state: "" });
  const [recDialog, setRecDialog] = useState<"start" | "stop" | null>(null);
  const [recNotice, setRecNotice] = useState<{ by?: string } | null>(null);
  const [recProblem, setRecProblem] = useState<string | null>(null);
  const recAsked = useRef(false);
  const recNow = useRef(rec);
  // A supervisor who watches: said as long as they do; the explanation can be closed.
  const [watched, setWatched] = useState<Watched | null>(null);
  const [watchCard, setWatchCard] = useState(false);
  // Live captions: the room's state for this page, the text on screen, how it looks, and what went wrong.
  const [caps, setCaps] = useState<CaptionsState>(noCaptions);
  const capsNow = useRef(caps);
  const capLines = useCaptionLines();
  const [look, setLook] = useCaptionLook();
  const [capSettings, setCapSettings] = useState(false);
  const [capProblem, setCapProblem] = useState<string | null>(null);
  const [capWarn, setCapWarn] = useState<{ reason: string; until: number } | null>(null);

  // To a breakout room: the ticket comes first, while still in the main room, which the server requires.
  const goTo = useCallback(async (n: number) => {
    try {
      pending.current = liveURL((await doorApi.post<{ ticket: string }>(`/${door.code}/ticket?breakout=${n}`)).ticket);
    } catch {
      toast({ tone: "bad", text: t("breakout.cantJoin") });
      return;
    }
    exit.current = { move: n };
    engine.current = null; // as in backToMain
    setS(null);
    setLobby([]);
    setPanel((p) => (p === "breakouts" || p === "host" ? null : p));
    setWhere(n);
  }, [door.code, t, toast]);
  const backToMain = useCallback((closed: boolean) => {
    exit.current = closed ? null : { back: true };
    // Nothing the old room still says counts from here: its last "ended", heard after the page has moved on, was taken
    // for the end of the meeting and put the person out of it.
    engine.current = null;
    setS(null);
    setWhere(0);
    // The main room tells about the breakout rooms again if they are still open, and says nothing if they closed.
    setBo(null);
    setMine(0);
  }, []);

  // The latest of what message handlers need, without restarting the engine when it changes.
  const watchNow = useRef<Watch>(prefs?.dataSaver ? "standard" : "auto");
  const live = useRef({ s, media, toggle, screen, where, goTo });
  live.current = { s, media, toggle, screen, where, goTo };
  const nameOf = useCallback((id: string) => live.current.s?.peers.find((p) => p.id === id)?.name ?? (id === live.current.s?.self?.id ? t("room.you") : ""), [t]);
  const collab = useCollab(nameOf);
  const handleCollab = collab.handle;
  const addCaption = capLines.add;
  const clearCaptions = capLines.clear;
  // Everyone is told when captions turn on: from then on, what they say is sent to be recognized.
  const captionsChanged = useCallback((x: CaptionsState) => {
    const was = capsNow.current;
    capsNow.current = x;
    setCaps(x);
    if (x.on && !was.on && !x.mine) toast({ tone: "info", text: t("cap.onNotice") });
    if (!x.mine) { clearCaptions(); setCapSettings(false); }
    if ((x.mine && !was.mine) || (x.offered && !was.offered)) setCapProblem(null);
  }, [t, toast, clearCaptions]);

  const onMessage = useCallback((m: ServerMessage) => {
    if (handleCollab(m)) return;
    switch (m.t) {
      case "welcome": {
        // Joining while the meeting is recorded: told before anything else.
        const x = (m.x as { recording?: RecordingState } | undefined)?.recording;
        if (x) { recNow.current = x; setRec(x); if (x.state) setRecNotice({ by: x.by }); }
        const w = (m.x as { watched?: Watched } | undefined)?.watched ?? null;
        setWatched((was) => { if (w && !was) setWatchCard(true); return w; });
        const c = (m.x as { captions?: CaptionsState } | undefined)?.captions;
        if (c) captionsChanged(c);
        return;
      }
      case "watched":
        setWatched((m.x as Watched | undefined) ?? null);
        setWatchCard(!!m.x);
        if (!m.x && m.from) toast({ tone: "info", text: t("watch.stopped", { name: m.from }) });
        return;
      case "captions": captionsChanged(m.x as CaptionsState); return;
      case "caption": {
        const x = m.x as { seq: number; text: string; final: boolean };
        addCaption({ from: m.from ?? "", seq: x.seq, text: x.text, final: x.final });
        return;
      }
      case "recording": {
        const x = m.x as RecordingState;
        if (!recNow.current.state && x.state && !recAsked.current) setRecNotice({ by: x.by });
        recNow.current = x;
        setRec(x);
        if (x.state) { setRecProblem(null); return; }
        setRecNotice(null);
        if (isProblem(m.reason)) setRecProblem(m.reason!);
        else if (recAsked.current && m.reason === "stopped") toast({ tone: "ok", text: t("rec.stopped") });
        recAsked.current = false;
        return;
      }
      case "muted":
        // Only ever off: the page turns its own microphone off, as asked or as the rules hold it.
        if (live.current.media.micOn) void live.current.toggle("mic");
        setMayUnmute(false);
        toast({ tone: "info", text: t(m.reason === "locked" ? "collab.micLocked" : "collab.mutedByHost") });
        return;
      case "unmute_ask":
        setMayUnmute(true);
        setAsked(nameOf(m.from ?? ""));
        return;
      case "breakouts": {
        const v = m.x as Breakouts;
        setBo(v.open ? v : null);
        if (!v.open) setMine(0);
        return;
      }
      case "breakout": {
        const x = m.x as { room: number; go: boolean };
        setMine(x.room);
        if (x.go && live.current.where === 0) void live.current.goTo(x.room);
        return;
      }
      case "announce": {
        const x = m.x as { name: string; text: string; room: number };
        setAnnouncement({ key: Date.now(), ...x });
        return;
      }
      case "help": toast({ tone: "info", text: t("breakout.helpSent") }); return;
      case "stop_share":
        live.current.screen?.stop();
        setScreen(null);
        toast({ tone: "info", text: t("collab.shareHostsOnly") });
        return;
      case "lobby": setLobby((m.x as Waiting[] | null) ?? []); return;
      case "locked": setLocked(Boolean(m.x)); return;
      case "notice":
        if (m.reason === "time_limit_soon" || m.reason === "closing") setNotice({ until: Number(m.x), closing: m.reason === "closing" });
        else if (m.reason === "captions_behind") setCapWarn({ reason: "behind", until: Date.now() + 8000 });
        else if (m.reason === "captions_unavailable") setCapProblem("unavailable");
        return;
      case "refused":
        if (m.id === "record") recAsked.current = false;
        if (m.id === "captions") {
          if (m.reason === "captions_unavailable") setCapProblem("unavailable");
          else toast({ tone: "bad", text: t(m.reason === "e2ee" ? "cap.notWithE2ee" : "cap.notAllowed") });
          return;
        }
        if (m.reason === "full") toast({ tone: "bad", text: t("room.fullCantAdmit") });
        else if (m.reason === "not_host") toast({ tone: "bad", text: t("errors.forbidden") });
        else if (m.reason) toast({ tone: "bad", text: t(`collab.refused_${m.reason}`) });
    }
  }, [t, toast, handleCollab, nameOf, captionsChanged, addCaption]);

  // One engine for each room the page is in; the page's own camera and microphone go to it as they change.
  useEffect(() => {
    const path = `/${door.code}/ticket${where ? `?breakout=${where}` : ""}`;
    const e: Engine = new Engine({
      ticket: async () => {
        const ready = pending.current;
        pending.current = null;
        return ready ?? liveURL((await doorApi.post<{ ticket: string }>(path)).ticket);
      },
      // An engine the page has moved on from says nothing more.
      onChange: (st) => { if (engine.current === e) setS(st); },
      onMessage,
      probeUrl: `${doorURL(door.code)}/probe`,
      secret: door.e2ee ? `${door.code}/${where}` : undefined,
      limits: door.media,
    });
    e.watch(watchNow.current);
    engine.current = e;
    // What the page sends now: from the start in every room (later changes reach it through the effects below).
    const { media: md, screen: sc } = live.current;
    if (md.micOn && md.mic) void e.setLocal("mic", md.mic);
    if (md.camOn && md.cam) void e.setLocal("cam", md.cam);
    if (sc) void e.setLocal("screen", sc);
    e.start();
    return () => {
      engine.current = null;
      const x = exit.current;
      exit.current = null;
      if (x?.move) e.moveTo(x.move);
      else if (x?.back) e.back();
      else e.leave();
    };
  }, [door.code, door.e2ee, door.media, onMessage, where]);

  useEffect(() => { void engine.current?.setLocal("mic", media.micOn ? media.mic : null); }, [media.mic, media.micOn]);
  useEffect(() => { void engine.current?.setLocal("cam", media.camOn ? media.cam : null); }, [media.cam, media.camOn]);
  useEffect(() => { void engine.current?.setLocal("screen", screen); }, [screen]);
  // While anyone sees captions, one's own speech is sent to be recognized (only with the microphone on).
  useSpeech(caps.on && media.micOn && where === 0, media.mic, (b) => engine.current?.sendSpeech(b),
    () => toast({ tone: "bad", text: t("cap.micFailed") }));
  useEffect(() => {
    if (!capWarn) return;
    const i = setTimeout(() => setCapWarn(null), Math.max(0, capWarn.until - Date.now()));
    return () => clearTimeout(i);
  }, [capWarn]);

  // The meeting is over for this person: the page says why.
  useEffect(() => {
    if (s && (s.status === "ended" || s.status === "failed")) {
      if (where > 0 && s.reason === "breakout_closed") {
        toast({ tone: "info", text: t("breakout.closed") });
        backToMain(true);
        return;
      }
      screen?.stop();
      onLeave(s.reason && OVER.has(s.reason) ? s.reason : s.status === "failed" ? "connection_lost" : "left");
    }
  }, [s, screen, onLeave, where, backToMain, t, toast]);

  const share = async () => {
    if (screen) { screen.stop(); return setScreen(null); }
    try {
      const st = await navigator.mediaDevices.getDisplayMedia({ video: { height: { max: door.media?.screenHeight ?? 1080 }, frameRate: { max: door.media?.screenFps ?? 15 } }, audio: false });
      const track = st.getVideoTracks()[0]!;
      track.contentHint = "detail"; // it is there to be read: when the connection is short, fewer pictures, not blurred ones
      track.addEventListener("ended", () => setScreen(null)); // the browser's own Stop sharing
      setScreen(track);
    } catch {
      /* the person chose nothing */
    }
  };

  const leave = () => { screen?.stop(); engine.current?.leave(); };
  const send = (m: object) => engine.current?.send(m);
  const record = (on: boolean) => { recAsked.current = on; setRecDialog(null); setRecProblem(null); send({ t: "record", on }); };

  // The shortcuts act on what the page shows now.
  const keys = useRef<(k: NonNullable<ReturnType<typeof shortcut>>) => void>(() => {});
  useEffect(() => {
    const down = (e: KeyboardEvent) => {
      const k = shortcut(e);
      if (!k || e.repeat || k === "list" && (e.target as HTMLElement).closest?.("input, textarea, [contenteditable]")) return;
      e.preventDefault();
      keys.current(k);
    };
    window.addEventListener("keydown", down);
    return () => window.removeEventListener("keydown", down);
  }, []);
  keys.current = (k) => { if (k === "mic" || k === "cam") void toggle(k); };

  if (!s || s.status === "connecting") return <Dark><p className="text-body">{t("room.joining")}</p></Dark>;
  if (s.status === "waiting")
    return (
      <WaitingScreen door={door} mirror={mirror} reason={s.reason === "host" ? "host" : "room"} media={media} onToggle={(k) => void toggle(k)}
        onDevices={() => setDevicesOpen(true)} onCancel={leave} devicesOpen={devicesOpen} closeDevices={() => setDevicesOpen(false)} choose={choose} />
    );

  const self = s.self;
  const runs = self?.role === "host" || self?.role === "cohost";
  const here = where ? bo?.rooms.find((r) => r.n === where) : undefined;
  const openBreakouts = (plan: Plan) => { setCreating(false); setAssigning(null); send({ t: "breakout_open", breakout: plan }); setPanel("breakouts"); };
  const micHeld = !runs && !collab.rules.unmute && !mayUnmute && !media.micOn;
  const recordable = where === 0 && mayRecord(door, runs);
  const captionable = where === 0 && (caps.offered || caps.mine);
  const toggleCaptions = () => {
    if (!caps.mine) setCapProblem(null);
    if (caps.mine) setCapSettings(false);
    send({ t: "captions", on: !caps.mine });
  };
  const openPanel = (p: Panel) => {
    setPanel((x) => (x === p ? null : p));
    if (p === "chat") collab.clearUnread();
    if (p === "polls") collab.seenPoll();
  };
  const watchAt = (w: Watch) => { watchNow.current = w; engine.current?.watch(w); };
  const pickLayout = (l: Layout) => {
    setLayout(l);
    setPinned("");
    // Kept for the next meeting too; if it can't be saved, it holds for this one.
    if (prefs) void api.put("/preferences", { ...prefs, layout: l }).catch(() => {});
  };
  const pick = (id: string) => (id === self?.id ? t("room.you") : s.peers.find((p) => p.id === id)?.name);
  const spotlit = collab.spotlight ? pick(collab.spotlight) : undefined;
  const pinnedName = pinned ? pick(pinned) : undefined;
  const mayShare = (runs || collab.rules.share !== "hosts" && !collab.guest?.noShare) && "getDisplayMedia" in (navigator.mediaDevices ?? {});
  const mayReact = runs || collab.rules.reactions;
  const cameras = media.devices.filter((d) => d.kind === "videoinput" && d.deviceId);
  const nextCamera = compact && media.camOn && cameras.length > 1
    ? () => void choose("cam", cameras[(cameras.findIndex((d) => d.deviceId === media.camId) + 1) % cameras.length]!.deviceId) : undefined;
  const floating = async () => {
    try {
      if (document.pictureInPictureElement) return void (await document.exitPictureInPicture());
      const v = floatingVideo();
      if (!v) return toast({ tone: "info", text: t("room.pipNothing") });
      await v.requestPictureInPicture();
    } catch { toast({ tone: "bad", text: t("room.pipFailed") }); }
  };
  const fullScreen = () => void (document.fullscreenElement ? document.exitFullscreen() : document.documentElement.requestFullscreen()).catch(() => {});
  const hand = () => send({ t: "hand", on: !self?.hand });
  const breakouts = runs && where === 0 ? () => (bo ? setPanel("breakouts") : setCreating(true)) : undefined;
  keys.current = (k) => {
    switch (k) {
      case "mic": if (!micHeld) void toggle("mic"); return;
      case "cam": void toggle("cam"); return;
      case "hand": return hand();
      case "chat": case "people": return openPanel(k);
      case "captions": if (captionable) toggleCaptions(); return;
      case "list": setView("keys");
    }
  };
  const secondary: Entry[] = [
    ...(door.e2ee ? [] : [{ label: t("collab.polls"), icon: "vote" as IconName, onSelect: () => openPanel("polls") }]),
    ...(breakouts ? [{ label: t("breakout.title"), icon: "split" as IconName, onSelect: breakouts }] : []),
    ...(recordable ? [{ label: t(rec.state ? "rec.stop" : "rec.record"), icon: (rec.state ? "square" : "circle-dot") as IconName, onSelect: () => setRecDialog(rec.state ? "stop" : "start") }] : []),
    { label: t("layout.title"), icon: "layout-grid", onSelect: () => setView("layout") },
    ...(document.fullscreenEnabled ? [{ label: t("room.fullScreen"), icon: "maximize" as IconName, onSelect: fullScreen }] : []),
    ...(document.pictureInPictureEnabled ? [{ label: t("room.pip"), icon: "picture-in-picture-2" as IconName, onSelect: () => void floating() }] : []),
    { label: t("conn.title"), icon: "signal", onSelect: () => openPanel("connection") },
    ...(door.media?.backgrounds && canReplace() ? [{ label: t("background.title"), icon: "image" as IconName, onSelect: () => setView("background") }] : []),
    ...(captionable && caps.mine ? [{ label: t("cap.title"), icon: "captions" as IconName, onSelect: () => setCapSettings((o) => !o) }] : []),
    { label: t("devices.settings"), icon: "settings", onSelect: () => setDevicesOpen(true) },
  ];
  const sheet: Entry[] = [
    { label: t("room.peopleCount", { count: s.peers.length + 1 }), icon: "users", onSelect: () => openPanel("people"), note: runs && lobby.length ? t("room.waitingCount", { count: lobby.length }) : undefined },
    { label: t("collab.chat"), icon: "message-square", onSelect: () => openPanel("chat"), note: collab.unread ? String(collab.unread) : undefined },
    ...(mayReact ? [{ label: t("collab.reactions"), icon: "smile" as IconName, onSelect: () => setReacting((r) => !r) }] : []),
    ...(captionable ? [{ label: t(caps.mine ? "cap.turnOff" : "cap.turnOn"), icon: "captions" as IconName, onSelect: toggleCaptions, disabled: !!capProblem && !caps.mine }] : []),
    { label: t(screen ? "room.stopShare" : "room.share"), icon: "monitor-up", onSelect: () => void share(), disabled: !mayShare, note: mayShare ? undefined : t("getDisplayMedia" in (navigator.mediaDevices ?? {}) ? "room.shareNotAllowed" : "room.shareNotHere") },
    ...secondary,
    ...(runs ? [{ label: t("collab.hostControls"), icon: "user-cog" as IconName, onSelect: () => openPanel("host") }] : []),
    { label: t("room.info"), icon: "info", onSelect: () => openPanel("info") },
  ];
  return (
    <div className="flex h-dvh flex-col bg-ink text-on-dark">
      <TopBar e2ee={!!door.e2ee} s={s} locked={locked} title={where ? roomName(t, { n: where, name: here?.name }) : door.title} onCamera={nextCamera}
        pill={<>{pinnedName ? <span className="flex min-w-0 items-center gap-6"><Icon name="pin" size={14} /><span className="truncate">{t("room.pinnedOnly", { name: pinnedName })}</span></span>
          : spotlit && <span className="flex min-w-0 items-center gap-6 rounded-pill bg-lav px-12 py-4 text-ink"><Icon name="star" size={14} /><span className="truncate">{t(collab.spotlight === self?.id ? "room.spotlitYou" : "room.spotlit", { name: spotlit })}</span></span>}{watched && <WatchedPill by={watched} />}<RecordingPill rec={rec} />{caps.on && where === 0 && <CaptionsChip />}{bo && (where ? <BreakoutPill label={roomName(t, { n: where, name: here?.name })} closes={bo.closes} /> : runs && <BreakoutPill label={t("breakout.title")} closes={bo.closes} />)}</>} />
      <Banners s={s} notice={notice} />
      <div className="flex min-h-0 flex-1 gap-12 px-8 md:px-12">
        <div className="relative flex min-w-0 flex-1">
          <Stage s={s} media={media} mirror={mirror} screen={screen} speakerId={media.speakerId} layout={layout} perPage={perPage} hideSelf={prefs?.hideSelf}
            pinned={pinned} spotlight={collab.spotlight} onPin={setPinned} want={(...a) => engine.current?.want(...a)}
            controls={<>
              <FloatButton on={media.micOn} off="bg-bad" icon={media.micOn ? "mic" : "mic-off"} label={t(media.micOn ? "devices.micOff" : "devices.micOn")} disabled={micHeld} onClick={() => void toggle("mic")} />
              <FloatButton on={!self?.hand} off="bg-lav text-text" icon="hand" label={t(self?.hand ? "collab.lowerHand" : "collab.raiseHand")} onClick={hand} />
            </>} />
          <FloatingReactions list={collab.floating} />
          <div className="pointer-events-none absolute inset-x-0 top-8 z-10 flex flex-col items-center gap-8 px-8 [&>*]:pointer-events-auto">
            {watched && watchCard && <WatchedCard by={watched} onClose={() => setWatchCard(false)} />}
            {recProblem && <RecordingProblem reason={recProblem} onClose={() => setRecProblem(null)} onRetry={recordable && !rec.state ? () => setRecDialog("start") : undefined} />}
            {where > 0 && <InBreakout name={roomName(t, { n: where, name: here?.name })} mayReturn={!!bo?.canReturn || runs}
              onHelp={() => send({ t: "help" })} onBack={() => backToMain(false)} />}
            {where === 0 && bo && !runs && (mine > 0 || bo.choose) && <RoomsOpen bo={bo} mine={mine} onJoin={(n) => void goTo(n)} />}
            {runs && panel !== "people" && <Knock lobby={lobby} send={send} onShow={() => setPanel("people")} />}
            {announcement && <AnnouncementCard a={announcement} onClose={() => setAnnouncement(null)} />}
          </div>
          {assigning && <AssignBoard count={assigning.count} people={s.peers} onCancel={() => setAssigning(null)}
            onOpen={(rooms) => openBreakouts({ rooms: rooms.map((people) => ({ name: "", people })), choose: false, canReturn: assigning.canReturn, minutes: assigning.minutes })} />}
          {reacting && (
            <div className="absolute inset-x-0 bottom-8 flex justify-center">
              <ReactionBar onPick={(what) => send({ t: "react", value: what })} />
            </div>
          )}
          {capSettings && caps.mine && (
            <div className="absolute inset-x-0 bottom-8 z-20 flex justify-center px-8">
              <CaptionSettings caps={caps} look={look} runs={runs} onLook={setLook} onLang={(l) => send({ t: "caption_lang", value: l })} onClose={() => setCapSettings(false)} />
            </div>
          )}
          {(caps.mine || capProblem) && where === 0 && (
            <div className={cx("pointer-events-none absolute inset-x-0 z-10 flex flex-col items-center gap-8 px-8", look.position === "top" ? "top-8" : "bottom-8", capSettings && "invisible")}>
              {capWarn && <CaptionsWarning reason={capWarn.reason} />}
              <CaptionBar lines={capLines.lines} look={look} nameOf={nameOf} problem={capProblem} />
            </div>
          )}
        </div>
        {panel === "people" && <PeoplePanel s={s} lobby={lobby} runs={runs} locked={locked} send={send} pinned={pinned} onPin={setPinned} spotlight={collab.spotlight} onClose={() => setPanel(null)} />}
        {panel === "connection" && <Side title={t("conn.title")} onClose={() => setPanel(null)}><ConnectionPanel s={s} onWatch={watchAt} /></Side>}
        {panel === "info" && <InfoPanel door={door} s={s} onClose={() => setPanel(null)} />}
        {panel === "chat" && <Side tall title={t("collab.chat")} onClose={() => setPanel(null)}><ChatPanel guestsOff={collab.guest?.noChat} chat={collab.chat} secret={door.e2ee} rules={collab.rules} runs={runs} selfId={self?.id} send={send} /></Side>}
        {panel === "polls" && <Side title={t("collab.polls")} onClose={() => setPanel(null)}><PollsPanel polls={collab.polls} runs={runs} send={send} /></Side>}
        {panel === "breakouts" && runs && bo && where === 0 && <Side title={t("breakout.title")} onClose={() => setPanel(null)}><BreakoutPanel bo={bo} secret={door.e2ee} send={send} onJoin={(n) => void goTo(n)} /></Side>}
        {panel === "host" && runs && <Side title={t("collab.hostControls")} onClose={() => setPanel(null)}><HostControls rules={collab.rules} locked={locked} send={send} people={s.peers} /></Side>}
      </div>
      {compact ? (
        <PhoneBar media={media} micHeld={micHeld} hand={!!self?.hand} alert={collab.unread > 0 || collab.newPoll || (runs && lobby.length > 0)}
          onMic={() => void toggle("mic")} onCam={() => void toggle("cam")} onHand={hand} onMore={() => setMore(true)} onLeave={() => (runs ? setLeaving(true) : leave())} />
      ) : <Toolbar door={door} media={media} screen={!!screen} mayShare={mayShare} mayReact={mayReact} more={secondary} runs={runs} panel={panel} people={s.peers.length + 1} waiting={runs ? lobby.length : 0}
        micHeld={micHeld} hand={!!self?.hand} reacting={reacting} unread={panel === "chat" ? 0 : collab.unread}
        newPoll={panel !== "polls" && collab.newPoll}
        onMic={() => void toggle("mic")} onCam={() => void toggle("cam")} onShare={() => void share()}
        onReact={() => setReacting((r) => !r)} onHand={hand}
        onPanel={openPanel} onLeave={leave} onEnd={() => setEnding(true)}
        title={where ? roomName(t, { n: where, name: here?.name }) : undefined}
        captions={captionable ? { mine: caps.mine, unavailable: !!capProblem && !caps.mine, onToggle: toggleCaptions } : undefined} />}
      {more && <MoreSheet items={sheet} onClose={() => setMore(false)} />}
      {view === "layout" && <LayoutDialog layout={layout} perPage={perPage} onLayout={pickLayout} onClose={() => setView(null)}
        onPerPage={(n) => { setPerPage(n); localStorage.setItem("riwaq.meet.tiles", String(n)); }} />}
      {view === "background" && <BackgroundDialog media={media} mirror={mirror} onPick={setBackdrop} onClose={() => setView(null)} />}
      {view === "keys" && <ShortcutsDialog onClose={() => setView(null)} />}
      {leaving && (
        <Dialog width={440} title={t("room.leaveTitle")} description={t("room.leaveHint")} onClose={() => setLeaving(false)}>
          <div className="flex flex-col gap-8 pb-24">
            <Button block onClick={leave}>{t("room.leave")}</Button>
            <Button block kind="danger" onClick={() => { setLeaving(false); send({ t: "end" }); }}>{t("room.endForEveryone")}</Button>
            <Button block kind="ghost" onClick={() => setLeaving(false)}>{t("room.cancel")}</Button>
          </div>
        </Dialog>
      )}
      {recDialog === "start" && <StartRecording door={door} onClose={() => setRecDialog(null)} onStart={() => record(true)} />}
      {recDialog === "stop" && <StopRecording rec={rec} onClose={() => setRecDialog(null)} onStop={() => record(false)} />}
      {recNotice && !recDialog && <RecordedNotice by={recNotice.by} onClose={() => setRecNotice(null)} onLeave={() => { setRecNotice(null); leave(); }} />}
      {creating && <CreateBreakouts people={s.peers} onClose={() => setCreating(false)} onOpen={openBreakouts}
        onAssign={(count, minutes, canReturn) => { setCreating(false); setAssigning({ count, minutes, canReturn }); }} />}
      {asked !== null && (
        <Dialog width={440} icon="mic" title={t("collab.askedTitle")} description={t("collab.askedHint", { name: asked || t("collab.aHost") })} onClose={() => setAsked(null)}
          onSubmit={() => { setAsked(null); if (!media.micOn) void toggle("mic"); }}
          footer={<><Button kind="secondary" onClick={() => setAsked(null)}>{t("collab.stayMuted")}</Button><Button type="submit" icon="mic">{t("collab.turnOn")}</Button></>} />
      )}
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

/** Somebody asks to come in: a host is told in words, where they are looking, and can answer there. */
function Knock({ lobby, send, onShow }: { lobby: Waiting[]; send: (m: object) => void; onShow: () => void }) {
  const { t } = useI18n();
  const [seen, setSeen] = useState<string[]>([]);
  const asking = lobby.filter((w) => w.reason === "room");
  const first = asking.find((w) => !seen.includes(w.id));
  if (!first) return null;
  return (
    <div className="flex w-[min(520px,calc(100vw-32px))] flex-wrap items-center gap-12 rounded-lg bg-surface p-16 text-text shadow-popover">
      <Avatar name={first.name} size={32} />
      <p role="status" className="min-w-0 flex-1 basis-160 text-small break-words">
        {asking.length === 1 ? t("room.asksToJoin", { name: first.name }) : t("room.waitingCount", { count: asking.length })}
      </p>
      <span className="flex items-center gap-8">
        {asking.length === 1 ? <>
          <Button kind="ghost" onClick={() => send({ t: "deny", id: first.id })}>{t("room.deny")}</Button>
          <Button onClick={() => send({ t: "admit", id: first.id })}>{t("room.admit")}</Button>
        </> : <Button onClick={onShow}>{t("room.showWaiting")}</Button>}
        <IconButton icon="x" kind="ghost" label={t("breakout.dismiss")} onClick={() => setSeen(asking.map((w) => w.id))} />
      </span>
    </div>
  );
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

export function TopBar({ e2ee, s, locked, pill, title, onCamera }: { e2ee: boolean; s: EngineState; locked: boolean; pill?: ReactNode; title?: string; onCamera?: () => void }) {
  const { t } = useI18n();
  const compact = useCompact();
  const [now, setNow] = useState(Date.now());
  useEffect(() => { const i = setInterval(() => setNow(Date.now()), 1000); return () => clearInterval(i); }, []);
  const first = Math.min(s.self?.joined ?? now, ...s.peers.map((p) => p.joined || now));
  const secs = Math.max(0, Math.floor((now - first) / 1000));
  const hms = [Math.floor(secs / 3600), Math.floor(secs / 60) % 60, secs % 60].map((n) => String(n).padStart(2, "0")).join(":");
  if (compact)
    return (
      <header className="shrink-0 px-12 pt-10 pb-8 text-small">
        <div className="flex min-h-44 items-center gap-12">
          <div className="min-w-0 flex-1"><p className="truncate font-medium"><bdi>{title}</bdi></p><span className="block text-caption text-on-dark-muted" dir="ltr" style={{ textAlign: "start" }}><span aria-label={t("room.elapsed")}>{hms}</span></span></div>
          {e2ee && <span className="flex shrink-0 items-center gap-6"><Icon name="lock" size={14} />{t("room.encryptedShort")}</span>}
          {onCamera && <IconButton icon="repeat" kind="dark" size={44} className="shrink-0" label={t("room.switchCamera")} onClick={onCamera} />}
        </div>
        <div className="flex flex-wrap items-center gap-8 pt-4 empty:hidden">{locked && <span className="flex items-center gap-6"><Icon name="lock" size={14} />{t("room.locked")}</span>}{pill}</div>
      </header>
    );
  return (
    <header className="flex h-56 shrink-0 items-center justify-between px-24 text-small">
      <div className="flex items-center gap-16">
        {e2ee && <span className="flex items-center gap-6 rounded-pill bg-lav px-12 py-4 text-ink"><Icon name="lock" size={14} />{t("room.encrypted")}</span>}
        {locked && <span className="flex items-center gap-6"><Icon name="lock" size={16} />{t("room.locked")}</span>}
        {pill}
      </div>
      <span className="flex items-center gap-6" dir="ltr"><Icon name="clock" size={16} /><span aria-label={t("room.elapsed")}>{hms}</span></span>
    </header>
  );
}

/** What the connection is doing, said only when it matters. */
function Banners({ s, notice }: { s: EngineState; notice: { until: number; closing: boolean } | null }) {
  const { t } = useI18n();
  let text = "", tone: "warn" | "info" = "info", icon: IconName = "loader-circle";
  if (s.status === "reconnecting") { text = t("room.reconnecting"); tone = "warn"; icon = "wifi-off"; }
  else if (s.status === "switching") text = t("room.switching");
  // Nothing can carry the meeting now (no media server, or too many people without one). It goes on by itself when
  // something can; until then nobody is heard or seen, which the page has to say.
  else if (s.status === "joined" && s.mode && !s.mode.mode) { text = t(/server/.test(s.mode.reason ?? "") ? "room.noMediaServer" : "room.noMedia"); tone = "warn"; icon = "wifi-off"; }
  else if (s.quality.level === "poor" || s.quality.level === "lost") { text = t(`room.weak_${s.quality.cause || "local"}`); tone = "warn"; icon = "signal-low"; }
  else if (notice && notice.until > Date.now()) { text = t(notice.closing ? "room.closing" : "room.timeLimitSoon", { count: Math.max(1, Math.round((notice.until - Date.now()) / 60000)) }); tone = "warn"; icon = "hourglass"; }
  if (!text) return null;
  return (
    <div role="status" className="flex justify-center px-12 pb-8">
      <span className={cx("flex items-center gap-8 rounded-pill px-16 py-8 text-small", tone === "warn" ? "bg-warn-bg text-warn" : "bg-ink-2 text-on-dark")}>
        <Icon name={icon} size={16} className={icon === "loader-circle" ? "animate-spin" : undefined} />{text}
      </span>
    </div>
  );
}

/** One action of the meeting, in the More menu or, on a phone, the More sheet. */
type Entry = { label: string; icon: IconName; onSelect: () => void; disabled?: boolean; note?: string };

function FloatButton({ on, off, icon, label, disabled, onClick }: { on: boolean; off: string; icon: IconName; label: string; disabled?: boolean; onClick: () => void }) {
  return <button type="button" aria-label={label} title={label} disabled={disabled} onClick={onClick} className={cx("flex size-44 shrink-0 items-center justify-center rounded-pill disabled:opacity-45", on ? "bg-ink-2 hover:bg-ink-3" : off)}><Icon name={icon} size={20} /></button>;
}

/** The five things a phone keeps at hand; everything else is one press away. */
function PhoneBar({ media, micHeld, hand, alert, onMic, onCam, onHand, onMore, onLeave }: { media: LocalMedia; micHeld: boolean; hand: boolean; alert: boolean; onMic: () => void; onCam: () => void; onHand: () => void; onMore: () => void; onLeave: () => void }) {
  const { t } = useI18n();
  return (
    <footer className="flex shrink-0 items-center justify-between gap-8 px-16 pt-12 pb-[max(16px,env(safe-area-inset-bottom))]">
      <FloatButton on={media.micOn} off="bg-bad" icon={media.micOn ? "mic" : "mic-off"} label={t(micHeld ? "collab.micHeld" : media.micOn ? "devices.micOff" : "devices.micOn")} disabled={micHeld} onClick={onMic} />
      <FloatButton on={media.camOn} off="bg-bad" icon={media.camOn ? "video" : "video-off"} label={t(media.camOn ? "devices.turnCamOff" : "devices.turnCamOn")} onClick={onCam} />
      <FloatButton on={!hand} off="bg-lav text-text" icon="hand" label={t(hand ? "collab.lowerHand" : "collab.raiseHand")} onClick={onHand} />
      <span className="relative"><FloatButton on off="" icon="ellipsis" label={t("room.more")} onClick={onMore} />{alert && <span className="pointer-events-none absolute end-0 top-0 size-12 rounded-pill bg-lav ring-2 ring-ink" />}</span>
      <button type="button" aria-label={t("room.leave")} title={t("room.leave")} onClick={onLeave} className="flex h-44 w-56 items-center justify-center rounded-pill bg-bad"><Icon name="phone-off" size={20} /></button>
    </footer>
  );
}

function MoreSheet({ items, onClose }: { items: Entry[]; onClose: () => void }) {
  const { t } = useI18n();
  return (
    <Dialog width={440} title={t("room.more")} onClose={onClose}>
      <ul className="-mx-8 pb-16">
        {items.map((i) => (
          <li key={i.label}><button type="button" disabled={i.disabled} onClick={() => { onClose(); i.onSelect(); }}
            className="flex min-h-48 w-full items-center gap-14 rounded-md px-8 text-start text-body hover:bg-canvas disabled:text-muted">
            <Icon name={i.icon} size={20} className="shrink-0" /><span className="flex-1">{i.label}</span>{i.note && <span className="text-end text-caption text-muted">{i.note}</span>}</button></li>
        ))}
      </ul>
    </Dialog>
  );
}

function Toolbar({ door, media, screen, mayShare, mayReact, more, runs, panel, people, waiting, micHeld, hand, reacting, unread, newPoll, onMic, onCam, onShare, onReact, onHand, onPanel, onLeave, onEnd, title, captions }: {
  door: Door; media: LocalMedia; screen: boolean; runs: boolean; panel: Panel | null; people: number; waiting: number;
  mayShare: boolean; mayReact: boolean; more: Entry[]; micHeld: boolean; hand: boolean; reacting: boolean; unread: number; newPoll: boolean;
  onMic: () => void; onCam: () => void; onShare: () => void; onReact: () => void; onHand: () => void;
  onPanel: (p: Panel) => void; onLeave: () => void; onEnd: () => void; title?: string;
  captions?: { mine: boolean; unavailable: boolean; onToggle: () => void };
}) {
  const { t, lang } = useI18n();
  const [now, setNow] = useState(new Date());
  useEffect(() => { const i = setInterval(() => setNow(new Date()), 30_000); return () => clearInterval(i); }, []);
  const round = (on: boolean, danger?: boolean) => cx("flex h-48 items-center justify-center gap-6 rounded-pill px-16 disabled:opacity-45", on ? "bg-ink-2 hover:bg-ink-3" : danger ? "bg-bad hover:bg-bad-dot" : "bg-lav text-text");
  const side = (p: Panel, icon: IconName, label: string, badge?: number | boolean, warn?: boolean) => (
    <span className="relative">
      <IconButton icon={icon} label={label} kind="dark" aria-pressed={panel === p} onClick={() => onPanel(p)} className={cx(panel === p && "bg-ink-2!")} />
      {badge ? <span className={cx("pointer-events-none absolute -end-2 -top-2 min-w-18 rounded-pill px-4 text-center text-caption text-ink", warn ? "bg-warn-dot" : "bg-lav")}>{badge === true ? "•" : badge}</span> : null}
    </span>
  );
  const micLabel = micHeld ? t("collab.micHeld") : media.micOn ? t("devices.micOff") : t("devices.micOn");
  return (
    <footer className="grid shrink-0 grid-cols-[1fr_auto_1fr] items-center gap-12 px-16 py-16">
      <div className="hidden min-w-0 items-center gap-10 text-small md:flex">
        <span dir="ltr">{new Intl.DateTimeFormat(lang === "ar" ? "ar-u-nu-latn" : "en-GB", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).format(now)}</span>
        <span className="h-16 border-s border-on-dark-muted" aria-hidden />
        <bdi className="truncate">{title ?? door.title}</bdi>
      </div>
      <div className="col-start-2 flex items-center gap-10">
        <button type="button" aria-pressed={media.micOn} onClick={onMic} disabled={micHeld} className={round(media.micOn, true)} aria-label={micLabel} title={micLabel}>
          <Icon name={media.micOn ? "mic" : "mic-off"} size={20} />
        </button>
        <button type="button" aria-pressed={media.camOn} onClick={onCam} className={round(media.camOn, true)} aria-label={media.camOn ? t("devices.turnCamOff") : t("devices.turnCamOn")} title={media.camOn ? t("devices.turnCamOff") : t("devices.turnCamOn")}>
          <Icon name={media.camOn ? "video" : "video-off"} size={20} />
        </button>
        {mayShare && (
          <button type="button" aria-pressed={screen} onClick={onShare} className={cx(round(!screen), screen && "bg-lav text-text")} aria-label={screen ? t("room.stopShare") : t("room.share")} title={screen ? t("room.stopShare") : t("room.share")}>
            <Icon name="monitor-up" size={20} />
          </button>
        )}
        {mayReact && (
          <button type="button" aria-pressed={reacting} onClick={onReact} className={cx(round(!reacting), reacting && "bg-lav text-text")} aria-label={t("collab.reactions")} title={t("collab.reactions")}>
            <Icon name="smile" size={20} />
          </button>
        )}
        <button type="button" aria-pressed={hand} onClick={onHand} className={cx(round(!hand), hand && "bg-lav text-text")} aria-label={hand ? t("collab.lowerHand") : t("collab.raiseHand")} title={hand ? t("collab.lowerHand") : t("collab.raiseHand")}>
          <Icon name="hand" size={20} />
        </button>
        {captions && (
          <button type="button" aria-pressed={captions.mine} onClick={captions.onToggle} disabled={captions.unavailable}
            className={cx(round(!captions.mine), captions.mine && "bg-lav text-text")} aria-label={t(captions.mine ? "cap.turnOff" : "cap.turnOn")} title={t(captions.mine ? "cap.turnOff" : "cap.turnOn")}>
            <Icon name={captions.mine ? "captions" : "captions-off"} size={20} />
          </button>
        )}
        {door.e2ee && (
          <button type="button" disabled className={round(true)} aria-label={t("cap.offWithE2ee")} title={t("cap.offWithE2ee")}><Icon name="captions-off" size={20} /></button>
        )}
        <Menu label={t("room.more")} className="min-w-240" triggerClassName={round(true)} trigger={<Icon name="ellipsis-vertical" size={20} />}
          items={more} />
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
        {side("info", "info", t("room.info"))}
        {side("people", "users", t("room.people"), waiting || people, waiting > 0)}
        {side("chat", "message-square", t("collab.chat"), unread)}
        {newPoll && side("polls", "vote", t("collab.polls"), true)}
        {runs && side("host", "user-cog", t("collab.hostControls"))}
      </div>
    </footer>
  );
}

/** A panel beside the meeting; on a phone it rises over it. tall: it fills its height and scrolls inside (chat). */
function Side({ title, onClose, children, tall }: { title: string; onClose: () => void; children: React.ReactNode; tall?: boolean }) {
  const { t } = useI18n();
  if (useCompact()) return <Dialog width={480} title={title} onClose={onClose}><div className={tall ? "h-[60dvh] pb-16" : "pb-24"}>{children}</div></Dialog>;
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

function PeoplePanel({ s, lobby, runs, locked, send, pinned, onPin, spotlight, onClose }: { pinned: string; onPin: (id: string) => void; spotlight: string; s: EngineState; lobby: Waiting[]; runs: boolean; locked: boolean; send: (m: object) => void; onClose: () => void }) {
  const { t } = useI18n();
  const all = [...(s.self ? [s.self] : []), ...s.peers];
  // Raised hands first, in the order they went up.
  const people = [...all.filter((p) => p.hand).sort((a, b) => a.hand! - b.hand!), ...all.filter((p) => !p.hand)];
  const selfIsHost = s.self?.role === "host";
  const [handOver, setHandOver] = useState<PeerView | null>(null);
  return (
    <Side title={t("room.peopleCount", { count: people.length })} onClose={onClose}>
      {handOver && (
        <Dialog width={440} icon="arrow-left-right" title={t("collab.makeHostTitle", { name: handOver.name })} description={t("collab.makeHostHint")}
          onClose={() => setHandOver(null)} onSubmit={() => { send({ t: "role", id: handOver.id, value: "host" }); setHandOver(null); }}
          footer={<><Button kind="secondary" onClick={() => setHandOver(null)}>{t("room.cancel")}</Button><Button type="submit">{t("collab.makeHost")}</Button></>} />
      )}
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
              {p.hand ? <Icon name="hand" size={16} label={t("collab.handRaised")} className="text-violet" /> : null}
              <Icon name={p.media.mic ? "mic" : "mic-off"} size={16} label={p.media.mic ? t("room.micOn") : t("room.micOff")} className={p.media.mic ? "" : "text-bad"} />
              {(!self || runs) && (
                <Menu label={t("room.actionsFor", { name: p.name })} className="min-w-220" triggerClassName="flex size-32 items-center justify-center rounded-pill hover:bg-subtle"
                  trigger={<Icon name="ellipsis-vertical" size={16} />}
                  items={[
                    ...(self ? [] : [{ label: t(pinned === p.id ? "room.unpinMe" : "room.pinMe"), icon: (pinned === p.id ? "pin-off" : "pin") as IconName, onSelect: () => onPin(pinned === p.id ? "" : p.id) }]),
                    ...(runs ? [{ label: t(spotlight === p.id ? "room.spotlightEnd" : "room.spotlightAll"), icon: "star" as IconName, onSelect: () => send({ t: "spotlight", id: spotlight === p.id ? "" : p.id }) }] : []),
                    ...(!canActOn ? [] : [
                    ...(p.hand ? [{ label: t("collab.lowerHand"), icon: "hand" as IconName, onSelect: () => send({ t: "lower", id: p.id }) }] : []),
                    p.media.mic
                      ? { label: t("collab.mute"), icon: "mic-off" as IconName, onSelect: () => send({ t: "mute", id: p.id }) }
                      : { label: t("collab.askUnmute"), icon: "mic" as IconName, onSelect: () => send({ t: "ask_unmute", id: p.id }) },
                    ...(!p.guest && p.role === "member" ? [{ label: t("room.makeCohost"), icon: "crown" as IconName, onSelect: () => send({ t: "role", id: p.id, value: "cohost" }) }] : []),
                    ...(selfIsHost && !p.guest ? [{ label: t("collab.makeHost"), icon: "arrow-left-right" as IconName, onSelect: () => setHandOver(p) }] : []),
                    ...(p.role === "cohost" ? [{ label: t("room.removeCohost"), icon: "user-round" as IconName, onSelect: () => send({ t: "role", id: p.id, value: "member" }) }] : []),
                    { label: t("room.remove"), icon: "user-x" as IconName, onSelect: () => send({ t: "remove", id: p.id }) },
                    ]),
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
        {door.e2ee && (
          <div>
            <dt className="text-muted">{t("details.security")}</dt>
            <dd className="mt-4 flex flex-col gap-8">
              <span className="flex items-center gap-8 font-medium"><Icon name="lock" size={16} />{t("room.encrypted")}</span>
              <span className="text-muted">{t("room.encryptedHint")}</span>
              {s.securityCode && s.peers.length > 0 && <>
                <span>{t("room.securityCode")}</span>
                <span dir="ltr" className="grid grid-cols-4 gap-x-12 gap-y-4 rounded-md bg-canvas px-14 py-10 text-center font-medium tabular-nums" data-testid="security-code">
                  {s.securityCode.split(" ").map((g, i) => <span key={i}>{g}</span>)}
                </span>
                <span className="text-muted">{t("room.securityCodeHint")}</span>
              </>}
            </dd>
          </div>
        )}
      </dl>
      <Button kind="secondary" icon="copy" className="mt-16" onClick={() => void copy()}>{t("meeting.copy")}</Button>
    </Side>
  );
}
