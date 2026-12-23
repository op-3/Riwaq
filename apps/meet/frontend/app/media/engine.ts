// The meeting's media, independent of any page: the live connection to Meet, the transport the server's mode asks
// for (direct, host device or server), this participant's own tracks, and the quality reports. Pages read its state
// and call its methods; it never touches the DOM.

import { canEncrypt } from "../lib/support";
import { Hosted } from "./hosted";
import { Mesh } from "./mesh";
import { probe } from "./probe";
import { Indicator, type Cause, type Level, type LegSample } from "./quality";
import { Sfu } from "./sfu";
import { Signal, type SignalState } from "./signal";
import { Secrecy } from "./secrecy";
import { relayHosts, type LegStats } from "./stats";
import type { Source, Transport } from "./transport";
import type { Limits, Watch } from "./limits";
import type { Caps, MediaState, ModeView, PeerView, Report, ServerMessage } from "./types";

export type Status = "connecting" | "waiting" | "joined" | "reconnecting" | "switching" | "ended" | "failed";

export interface EngineState {
  status: Status;
  /** Why it waits ("room": to be let in, "host": for a host to arrive), or why it ended. */
  reason?: string;
  self?: PeerView;
  peers: PeerView[];
  mode?: ModeView;
  tracks: Record<string, Partial<Record<Source, MediaStreamTrack>>>;
  speaking: Record<string, number>;
  quality: { level: Level; cause: Cause };
  /** What this person chose to receive. */
  watch: Watch;
  /** The last measurement of this participant's own connections. */
  measured?: { legs: Record<string, LegStats>; at: number };
  /** How long the last change of mode took, from the server's message to the first media again (ms). */
  lastSwitchMs?: number;
  /** In an encrypted meeting: the same for everyone in the room when nobody is in between (secrecy.ts). */
  securityCode?: string;
}

export interface EngineOptions {
  ticket: () => Promise<string>;
  onChange: (s: EngineState) => void;
  /** Messages the media engine does not handle itself (chat, polls, moderation…). */
  onMessage?: (m: ServerMessage) => void;
  /** The meeting is encrypted end to end: which room this is. Decided at the door; no server message turns it off. */
  secret?: string;
  statsEvery?: number;
  /** The connection check's address; its upload figure lets this device be considered as a host. */
  probeUrl?: string;
  /** The organization's limits on what this page sends. */
  limits?: Limits;
}

export function detectCaps(measured?: Record<string, LegStats>, probedUpKbps = 0): Caps {
  const ua = navigator.userAgent;
  const browser = /Edg\//.test(ua) ? "chrome" : /Firefox\//.test(ua) ? "firefox" : /Chrome\//.test(ua) ? "chrome" : /Safari\//.test(ua) ? "safari" : "other";
  const mobile = (navigator as Navigator & { userAgentData?: { mobile?: boolean } }).userAgentData?.mobile ?? /Mobi|Android|iPhone|iPad/.test(ua);
  const legs = Object.values(measured ?? {}).filter((l) => l.connected);
  let reach: Caps["reach"] = "unknown";
  if (legs.length) {
    if (legs.every((l) => l.relayed)) reach = "relay";
    else if (legs.some((l) => !l.relayed && l.candidate === "host")) reach = "public";
    else if (legs.some((l) => !l.relayed)) reach = "cone";
  }
  // The congestion controller only probes up to what is being sent, so the connection check's figure counts too.
  const uplink = Math.round(Math.max(probedUpKbps, ...legs.map((l) => l.availableSendKbps)));
  return { browser, mobile, cores: navigator.hardwareConcurrency || 0, uplinkKbps: uplink, reach, battery, forward: typeof RTCRtpSender !== "undefined", e2ee: canEncrypt() };
}

let battery: Caps["battery"] = "unknown";
if (typeof navigator !== "undefined" && "getBattery" in navigator) {
  void (navigator as Navigator & { getBattery(): Promise<{ charging: boolean; addEventListener(t: string, f: () => void): void }> })
    .getBattery().then((b) => {
      const set = () => (battery = b.charging ? "charging" : "battery");
      set();
      b.addEventListener("chargingchange", set);
    }).catch(() => {});
}

export class Engine {
  state: EngineState = { status: "connecting", peers: [], tracks: {}, speaking: {}, quality: { level: "good", cause: "" }, watch: "auto" };
  private signal: Signal;
  private transport?: Transport;
  private local = new Map<Source, MediaStreamTrack | null>();
  private ice: RTCIceServer[] = [];
  private indicator = new Indicator();
  private statsTimer?: ReturnType<typeof setInterval>;
  private switchStarted = 0;
  private caps: Caps;
  private secrecy?: Secrecy;
  private lastCaps = "";
  private probedUp = 0;
  private probed = false;
  private stopped = false;
  // Connections that have been up at least once, by epoch and peer: one that is still being set up is connecting,
  // not lost.
  private everUp = new Set<string>();

  constructor(private o: EngineOptions) {
    this.caps = detectCaps();
    if (o.secret) this.secrecy = new Secrecy(o.secret, {
      send: (m) => this.signal.send(m),
      mediaKey: (peer, raw, index) => { if (this.transport instanceof Sfu) this.transport.mediaKey(peer, raw, index); },
      code: (securityCode) => this.set({ securityCode }),
    });
    this.signal = new Signal({
      ticket: o.ticket,
      caps: () => ({ ...this.caps, key: this.secrecy?.publicKey }),
      onMessage: (m) => this.message(m),
      onState: (s, reason) => this.signalState(s, reason),
    });
  }

  start() {
    if (this.secrecy) {
      this.secrecy.init().then(() => { if (!this.stopped) this.signal.start(); }, () => this.stop("no_e2ee", "failed"));
    } else this.signal.start();
    this.statsTimer = setInterval(() => void this.report(), this.o.statsEvery ?? 2000);
    if (typeof window !== "undefined") window.addEventListener("online", this.online);
  }

  private online = () => this.signal.nudge();

  /** Speech for live captions: 16 kHz mono 16-bit audio from one's own microphone. */
  sendSpeech(b: ArrayBuffer) {
    this.signal.sendBinary(b);
  }

  /** Sends a message on the live connection (collaboration, moderation). */
  send(m: object) {
    const chat = m as { t?: string; text?: string };
    if (this.secrecy && chat.t === "chat") return this.secrecy.chat(chat.text ?? "");
    this.signal.send(m);
  }

  leave() {
    this.stop("left");
  }

  /** Leaves the meeting's room for a breakout room, keeping one's place in it: the page has joined that room already. */
  moveTo(room: number) {
    this.stop("moved", "ended", { t: "move", value: String(room) });
  }

  /** Leaves a breakout room for the meeting's main room: still in the meeting. */
  back() {
    this.stop("moved", "ended", { t: "back" });
  }

  private stop(reason: string, status: Status = "ended", last?: object) {
    // Closing the live connection reports that it closed, which asks to stop again: the first reason stands.
    if (this.stopped) return;
    this.stopped = true;
    clearInterval(this.statsTimer);
    if (typeof window !== "undefined") window.removeEventListener("online", this.online);
    this.transport?.close();
    this.transport = undefined;
    this.secrecy?.close();
    this.signal.close(last);
    this.set({ status, reason, tracks: {}, speaking: {} });
  }

  private set(p: Partial<EngineState>) {
    this.state = { ...this.state, ...p };
    this.o.onChange(this.state);
  }

  private signalState(s: SignalState, reason?: string) {
    if (s === "reconnecting") this.set({ status: "reconnecting" });
    if (s === "closed" && this.state.status !== "ended") this.stop(reason ?? "connection_lost", reason === "connection_lost" ? "failed" : "ended");
  }

  /** This participant's own media: a track, or null to stop sending it. */
  async setLocal(source: Source, track: MediaStreamTrack | null) {
    this.local.set(source, track);
    await this.transport?.setLocal(source, track);
    this.signal.send({ t: "media", media: this.mediaState() });
    if (this.state.self) this.set({ self: { ...this.state.self, media: this.mediaState() } });
  }

  private mediaState(): MediaState {
    const on = (s: Source) => { const t = this.local.get(s); return !!t && t.readyState === "live" && t.enabled; };
    return { mic: on("mic"), cam: on("cam"), screen: on("screen") };
  }

  want(peer: string, source: Source, size: { width: number; height: number } | null) {
    this.transport?.want(peer, source, size);
  }

  /** Receive less video, or none; what the others receive does not change. */
  watch(w: Watch) {
    this.set({ watch: w });
    this.transport?.watch(w);
  }

  /** In an encrypted meeting: false, and the visit is over, when the server's list of people can't be right. */
  private secure(self: PeerView, peers: PeerView[], back = false): boolean {
    if (!this.secrecy || this.secrecy.setPeers(self.id, peers, back)) return true;
    this.stop("encryption_failed", "failed");
    return false;
  }

  private message(m: ServerMessage) {
    if (this.stopped) return;
    switch (m.t) {
      case "welcome":
        if (!m.self || !this.secure(m.self, m.peers ?? [], this.state.self?.id === m.self.id && this.state.status !== "waiting")) return;
        if (m.ice) this.ice = m.ice;
        this.set({ self: m.self, peers: m.peers ?? [], status: this.state.status === "switching" ? "switching" : "joined" });
        if (m.mode) this.applyMode(m.mode);
        this.signal.send({ t: "media", media: this.mediaState() });
        // The page also needs the welcome: it carries the meeting's shared state (rules, chat, polls).
        this.o.onMessage?.(m);
        return;
      case "waiting":
        // Held in the waiting room: no media until a host lets this person in, then a welcome comes.
        this.set({ status: "waiting", reason: m.reason, self: m.self });
        return;
      case "join":
        if (m.peer) {
          const peers = [...this.state.peers.filter((p) => p.id !== m.peer!.id), m.peer];
          if (!this.secure(this.state.self!, peers)) return;
          this.set({ peers });
        }
        this.transport?.setPeers(this.peerIds());
        return;
      case "peer":
        if (m.peer && m.peer.id === this.state.self?.id) {
          // About oneself: a hand up or down, or a new role. What one's own camera and microphone do is known here first.
          this.set({ self: { ...m.peer, media: this.mediaState() } });
        } else if (m.peer) {
          const peers = this.state.peers.map((p) => (p.id === m.peer!.id ? m.peer! : p));
          if (!this.secure(this.state.self!, peers)) return;
          this.set({ peers });
          this.transport?.setPeers(this.peerIds());
        }
        return;
      case "leave": {
        const tracks = { ...this.state.tracks };
        delete tracks[m.id!];
        const peers = this.state.peers.filter((p) => p.id !== m.id);
        if (!this.secure(this.state.self!, peers)) return;
        this.set({ peers, tracks });
        this.transport?.setPeers(this.peerIds());
        return;
      }
      case "signal":
        if (m.epoch !== this.state.mode?.epoch || !m.from) return;
        if (this.secrecy) {
          const t = this.transport, from = m.from;
          this.secrecy.openSignal(from, m.epoch!, m.data, (d) => { if (this.transport === t) t?.signal(from, d); });
        } else this.transport?.signal(m.from, m.data);
        return;
      case "key":
        if (m.from) this.secrecy?.openKey(m.from, m.data);
        return;
      case "chat":
        if (this.secrecy) {
          const line = m.x as { from: string; sealed?: unknown };
          this.secrecy.openChat(line.from, line.sealed, (text) => {
            this.o.onMessage?.({ ...m, x: { ...line, text: text ?? "", unreadable: text === undefined } });
          });
          return;
        }
        break;
      case "pong":
        return;
    }
    this.o.onMessage?.(m);
  }

  private peerIds() {
    // In host mode a person who lost their connection is out of the media until they are back.
    return this.state.peers.filter((p) => !p.away || this.state.mode?.mode !== "host").map((p) => p.id);
  }

  private applyMode(v: ModeView) {
    const cur = this.state.mode;
    if (cur && cur.epoch === v.epoch) {
      if (v.token && this.transport?.mode === "sfu") return; // same epoch: a resumed connection, keep the media
      this.set({ mode: v });
      return;
    }
    const first = !cur?.mode;
    this.transport?.close();
    this.transport = undefined;
    this.set({ mode: v, tracks: {}, speaking: {}, status: v.mode ? (first ? "joined" : "switching") : "joined" });
    if (!v.mode || !this.state.self) return;
    this.switchStarted = first ? 0 : performance.now();
    const ev = {
      track: (peer: string, source: Source, track: MediaStreamTrack | null) => this.track(peer, source, track),
      signal: (to: string, data: unknown) => {
        if (this.secrecy) this.secrecy.signal(to, v.epoch, data);
        else this.signal.send({ t: "signal", to, epoch: v.epoch, data });
      },
      broken: (peers: string[]) => this.signal.send({ t: "broken", epoch: v.epoch, broken: peers }),
      quiet: () => this.signal.check(),
      speaking: (levels: Record<string, number>) => this.set({ speaking: levels }),
      failed: (reason: string) => {
        this.set({ reason });
        if (reason === "server_lost") this.signal.send({ t: "server_down", epoch: v.epoch });
      },
      serverDown: () => this.signal.send({ t: "server_down", epoch: v.epoch }),
    };
    const self = this.state.self.id;
    const hosts = relayHosts(this.ice);
    if (v.mode === "direct") this.transport = new Mesh(self, this.ice, hosts, ev, this.o.limits);
    else if (v.mode === "host") this.transport = new Hosted(self, v.host!, this.ice, hosts, ev, v.streamKbps, this.o.limits);
    else this.transport = new Sfu({ url: v.url!, token: v.token!, sealed: !!this.secrecy, limits: this.o.limits }, ev);
    if (v.mode === "sfu") this.secrecy?.mediaKeys();
    this.transport.watch(this.state.watch);
    for (const [s, t] of this.local) void this.transport.setLocal(s, t);
    this.transport.setPeers(this.peerIds());
  }

  private track(peer: string, source: Source, track: MediaStreamTrack | null) {
    const mine = { ...(this.state.tracks[peer] ?? {}) };
    if (track) mine[source] = track;
    else delete mine[source];
    const patch: Partial<EngineState> = { tracks: { ...this.state.tracks, [peer]: mine } };
    if (track && this.switchStarted) {
      patch.lastSwitchMs = Math.round(performance.now() - this.switchStarted);
      patch.status = "joined";
      this.switchStarted = 0;
    }
    this.set(patch);
  }

  private reporting = false;

  private async report() {
    const t = this.transport;
    // A busy device can take longer than the interval to gather stats: never measure twice at once.
    if (!t || this.signal.state !== "open" || this.reporting) return;
    this.reporting = true;
    let m: Awaited<ReturnType<typeof t.measure>>;
    try {
      m = await t.measure();
    } finally {
      this.reporting = false;
    }
    const epoch = this.state.mode?.epoch ?? 0;
    for (const [peer, l] of Object.entries(m.legs)) if (l.connected) this.everUp.add(`${epoch}:${peer}`);
    // The connection check fills the link for a moment: it waits until this person's connections are up, so it
    // never slows down joining.
    if (this.o.probeUrl && !this.probed && Object.values(m.legs).every((l) => l.connected)) {
      this.probed = true;
      void probe(this.o.probeUrl).then((p) => {
        this.probedUp = p.upKbps ?? 0;
        this.caps = detectCaps(this.state.measured?.legs, this.probedUp);
      });
    }
    const legs: LegSample[] = Object.entries(m.legs).filter(([peer, l]) => l.connected || this.everUp.has(`${epoch}:${peer}`)).map(([peer, l]) => ({
      peer, connected: l.connected, rttMs: l.rttMs, lossPct: l.lossPct, recvKbps: l.recvKbps, relayed: l.relayed,
      theirs: this.state.peers.find((p) => p.id === peer)?.quality,
    }));
    const all = Object.values(m.legs);
    const sum = (f: (l: LegStats) => number) => all.reduce((a, l) => a + f(l), 0);
    const worst = (f: (l: LegStats) => number) => all.reduce((a, l) => Math.max(a, f(l)), 0);
    const limited = all.find((l) => l.limited !== "none")?.limited ?? "none";
    const q = this.indicator.push({ at: performance.now(), legs, sendKbps: sum((l) => l.sendKbps), availableSendKbps: worst((l) => l.availableSendKbps), limited, serverMode: m.serverMode });
    const top = all.reduce<LegStats | undefined>((a, l) => (!a || l.sentHeight > a.sentHeight ? l : a), undefined);
    const report: Report = {
      quality: q.level, cause: q.cause, sendKbps: Math.round(sum((l) => l.sendKbps)), recvKbps: Math.round(sum((l) => l.recvKbps)),
      rttMs: Math.round(worst((l) => l.rttMs)), lossPct: +worst((l) => l.lossPct).toFixed(2), relayed: all.some((l) => l.relayed),
      cpu: limited, width: top?.sentWidth, height: top?.sentHeight, fps: top ? +top.sentFps.toFixed(1) : undefined,
      freezes: sum((l) => l.freezes), reconnects: m.reconnects,
      legs: Object.fromEntries(Object.entries(m.legs).map(([id, l]) => [id, { state: l.connected ? "connected" : "disconnected", rttMs: Math.round(l.rttMs), lossPct: +l.lossPct.toFixed(2), kbps: Math.round(l.recvKbps), relayed: l.relayed }])),
    };
    this.signal.send({ t: "stats", stats: report });
    // Changed to another connection, and nobody sends anything that would show it: it is done once connected.
    if (this.switchStarted && all.length > 0 && all.every((l) => l.connected)) {
      this.switchStarted = 0;
      this.set({ status: "joined" });
    }
    this.set({ quality: { level: q.level, cause: q.cause }, measured: { legs: m.legs, at: Date.now() } });
    this.caps = detectCaps(m.legs, this.probedUp);
    const key = JSON.stringify(this.caps);
    if (key !== this.lastCaps) {
      this.lastCaps = key;
      this.signal.send({ t: "caps", caps: this.caps });
    }
  }
}
