// One RTCPeerConnection to one other participant, used by direct mode (one leg per person) and host-device mode
// (the host has one leg per person, everyone else one leg to the host).
//
// Negotiation follows the "perfect negotiation" pattern of the WebRTC specification: both sides may offer, the
// polite side yields on a collision. Two additions, both measured: signals are handled one at a time, in the order
// they came; and the impolite side makes the first offer of each connection (the polite one waits until that
// exchange is done, then offers what it has). When both offered at once at the start, with three or more
// transceivers, Chromium either renegotiated without end or left the polite side holding an offer it never
// answered, and the two never connected. The same happened later, when both added a track at the same moment (a
// camera that starts just after joining): so the polite side asks for a turn before each offer, and the impolite one
// gives it when it has no offer of its own under way, then holds its own until that offer has come. Rolling back
// remains only for a turn that was lost on the way. Every sending transceiver is created with addTransceiver and carries a label
// ("cam", "mic", "screen", or "<peer>/cam" for media a host forwards), sent with the description that introduces
// it, so the other side knows what each track is.
//
// Repair: the impolite side alone restarts ICE after 3 s disconnected or at once when it failed; a leg that is
// still not connected 12 s later is rebuilt from scratch, and one that fails twice after that is reported as broken.
// A path can also die while the browser still calls it connected (an address that changed under a NAT): browsers
// notice only after about 5 s. A heartbeat on a small data channel, once a second, finds it after 2.5 s; media
// can't serve, since someone with camera and microphone off sends none.

import type { Watch } from "./limits";
import { Meter, type LegStats } from "./stats";

export interface LegEvents {
  signal(data: LegSignal): void;
  track(label: string, track: MediaStreamTrack | null): void;
  state(s: RTCPeerConnectionState): void;
  broken(): void;
  /** Nothing heard from the other side for a while: the network may be gone, so the signaling may be stuck too. */
  quiet(): void;
}

export interface LegSignal {
  description?: RTCSessionDescriptionInit;
  candidate?: RTCIceCandidateInit | null;
  labels?: Record<string, string>; // mid -> label
  ask?: true; // the polite side wants to offer
  go?: true; // the impolite side lets it
  video?: Watch; // what the side that sends this wants to receive
  reset?: number; // the other side rebuilt its connection: generation
}

interface Sending {
  label: string;
  kind: "audio" | "video";
  transceiver: RTCRtpTransceiver;
  track: MediaStreamTrack | null;
}

const audioParams = (first: boolean): RTCRtpEncodingParameters => ({ ...(first ? { priority: "high", networkPriority: "high" } : {}), maxBitrate: 64_000 } as RTCRtpEncodingParameters);

/** The most this connection may send (kbit/s), and whether sound goes before video when there is too little for both. */
export interface Bounds { camera: number; screen: number; audioFirst: boolean }

/** How long a turn to offer is waited for, or kept for the other side. */
const TURN = 3000;

/** The height of camera pictures in a meeting carried by a host device. */
const FORWARDED = 360;

/** Headroom only, never a target: the congestion controller of each connection decides what it can carry. */
export function videoHeadroom(height: number, screen: boolean): number {
  if (screen) return 4_000_000;
  if (height >= 1080) return 4_500_000;
  if (height >= 720) return 2_500_000;
  if (height >= 540) return 1_500_000;
  return 900_000;
}

export class Leg {
  pc!: RTCPeerConnection;
  private makingOffer = false;
  private ignoreOffer = false;
  private srdAnswerPending = false;
  /** Whether a description from the other side was applied to this connection: until then the polite side waits. */
  private exchanged = false;
  private inbox: Promise<void> = Promise.resolve();
  private asking?: ReturnType<typeof setTimeout>; // polite: asked for a turn, which has not come yet
  private asked = false; // impolite: the other side waits for a turn
  private given?: ReturnType<typeof setTimeout>; // impolite: the other side has the turn
  private sending = new Map<string, Sending>();
  private labels = new Map<string, string>(); // remote mid -> label
  private pendingTracks = new Map<string, MediaStreamTrack>(); // mid -> track waiting for its label
  private meter: Meter;
  private generation = 0;
  private repairTimer?: ReturnType<typeof setTimeout>;
  private rebuildTimer?: ReturnType<typeof setTimeout>;
  private failures = 0;
  private closed = false;
  private hb?: RTCDataChannel;
  private heard = 0;
  private lastRestart = 0;
  private beat: ReturnType<typeof setInterval>;
  reconnects = 0;
  /** What the other side wants to receive from here, and what this side wants from there. */
  private theirs: Watch = "auto";
  private mine: Watch = "auto";

  constructor(
    readonly peer: string,
    readonly polite: boolean,
    private ice: RTCIceServer[],
    private ev: LegEvents,
    private relayHosts: string[] = [],
    /** Host mode, on the host: every camera stream it sends, its own and forwarded, is held to this budget (kbit/s)
     * and to 360p. Measured without it: the host encoded (n-1)² streams at 540–720p, ran at 3–5 fps and used three
     * processor threads with four people. */
    private streamKbps?: number,
    private bounds: Bounds = { camera: Infinity, screen: Infinity, audioFirst: true },
  ) {
    this.meter = new Meter(relayHosts);
    this.build();
    this.beat = setInterval(() => this.pulse(), 1000);
  }

  private pulse() {
    if (this.hb?.readyState === "open") {
      try {
        this.hb.send(".");
      } catch {
        /* closing */
      }
    }
    const now = performance.now();
    if (this.closed || this.pc.connectionState !== "connected" || !this.heard) return;
    // Both sides notice; the impolite one restarts first, the polite one only if that did not happen.
    if (now - this.heard > (this.polite ? 4500 : 2500) && now - this.lastRestart > 5000) {
      this.lastRestart = now;
      this.ev.quiet();
      this.reconnects++;
      this.pc.restartIce();
    }
  }

  private build() {
    const pc = new RTCPeerConnection({ iceServers: this.ice, iceTransportPolicy: "all", bundlePolicy: "max-bundle" });
    this.pc = pc;
    this.meter = new Meter(this.relayHosts);
    this.heard = 0;
    this.exchanged = false;
    this.asked = false;
    clearTimeout(this.asking);
    clearTimeout(this.given);
    this.asking = this.given = undefined;
    const hb = pc.createDataChannel("live", { negotiated: true, id: 0, ordered: false, maxRetransmits: 0 });
    hb.onopen = hb.onmessage = () => {
      if (pc === this.pc) this.heard = performance.now();
    };
    this.hb = hb;
    pc.onnegotiationneeded = () => {
      // The browser asks again once the exchange under way returns the connection to stable.
      if (pc !== this.pc || this.given || (this.polite && !this.exchanged)) return;
      if (this.polite) this.ask();
      else void this.offer();
    };
    pc.onsignalingstatechange = () => {
      if (pc === this.pc) this.give();
    };
    pc.onicecandidate = ({ candidate }) => {
      if (pc === this.pc) this.ev.signal({ candidate: candidate ? candidate.toJSON() : null });
    };
    pc.ontrack = ({ track, transceiver }) => {
      if (pc !== this.pc) return;
      const mid = transceiver.mid ?? "";
      const label = this.labels.get(mid);
      if (label) this.ev.track(label, track);
      else this.pendingTracks.set(mid, track);
      track.addEventListener("ended", () => this.labels.get(mid) && this.ev.track(this.labels.get(mid)!, null));
    };
    pc.onconnectionstatechange = () => {
      if (pc !== this.pc) return;
      this.ev.state(pc.connectionState);
      this.watch();
    };
    // Sending transceivers carry over a rebuild.
    const prev = [...this.sending.values()];
    this.sending.clear();
    for (const s of prev) this.addSender(s.label, s.track, s.kind);
  }

  private async offer() {
    const pc = this.pc;
    try {
      this.makingOffer = true;
      await pc.setLocalDescription();
      if (pc === this.pc) this.ev.signal({ description: pc.localDescription!.toJSON(), labels: this.ownLabels() });
    } catch {
      /* a newer negotiation replaced this one */
    } finally {
      this.makingOffer = false;
    }
  }

  private ask() {
    if (this.asking || this.closed) return;
    this.ev.signal({ ask: true });
    // The question or its answer can be lost while the live connection is replaced: ask again.
    this.asking = setTimeout(() => {
      this.asking = undefined;
      this.ask();
    }, TURN);
  }

  /** Gives the other side its turn, once nothing of one's own is under way. */
  private give() {
    if (!this.asked || this.closed || this.makingOffer || this.pc.signalingState !== "stable") return;
    this.asked = false;
    clearTimeout(this.given);
    this.given = setTimeout(() => {
      this.given = undefined;
      void this.offer(); // the turn was not used: what was held back meanwhile goes now
    }, TURN);
    this.ev.signal({ go: true });
  }

  private ownLabels(): Record<string, string> {
    const out: Record<string, string> = {};
    for (const s of this.sending.values()) if (s.transceiver.mid) out[s.transceiver.mid] = s.label;
    return out;
  }

  private addSender(label: string, track: MediaStreamTrack | null, kind: "audio" | "video") {
    const t = this.pc.addTransceiver(this.sent(track, kind) ?? kind, { direction: "sendonly", sendEncodings: [kind === "audio" ? audioParams(this.bounds.audioFirst) : {}] });
    const s: Sending = { label, kind, transceiver: t, track };
    this.sending.set(label, s);
    if (track) void this.tune(s);
    return s;
  }

  /** A side that wants sound only gets no video, which is what spares its connection. */
  private sent(track: MediaStreamTrack | null, kind: "audio" | "video") {
    return kind === "video" && this.theirs === "off" ? null : track;
  }

  /** Changes how much may be sent, for instance when a screen is shared beside the camera. */
  async limit(b: Bounds) {
    this.bounds = b;
    for (const s of this.sending.values()) await this.tune(s);
  }

  /** Asks the other side for less video, or none, from now on. */
  wants(w: Watch) {
    if (w === this.mine) return;
    this.mine = w;
    if (this.pc.connectionState === "connected") this.ev.signal({ video: w });
  }

  /** Sends a track under a label, replacing what was sent before; null stops sending without renegotiating. */
  async send(label: string, track: MediaStreamTrack | null, kind: "audio" | "video") {
    const s = this.sending.get(label);
    if (!s) {
      if (track) this.addSender(label, track, kind);
      return;
    }
    s.track = track;
    await s.transceiver.sender.replaceTrack(this.sent(track, s.kind));
    if (track) await this.tune(s);
  }

  /** Stops a label for good (a forwarded person left): the transceiver is stopped and the other side told. */
  drop(label: string) {
    const s = this.sending.get(label);
    if (!s) return;
    this.sending.delete(label);
    try {
      s.transceiver.stop();
    } catch {
      /* closed */
    }
  }

  private async tune(s: Sending) {
    const sender = s.transceiver.sender;
    const track = s.track;
    if (!track || track.kind !== "video") return;
    const screen = s.label.endsWith("screen");
    try {
      if ("contentHint" in track) track.contentHint = screen ? "detail" : "motion";
      const p = sender.getParameters();
      if (!p.encodings?.length) return;
      const h = track.getSettings().height ?? 720;
      const camera = !screen && this.theirs === "standard" && !s.label.includes("/") ? FORWARDED : h;
      p.encodings[0]!.maxBitrate = Math.min(videoHeadroom(Math.min(h, camera), screen), (screen ? this.bounds.screen : this.bounds.camera) * 1000);
      p.encodings[0]!.scaleResolutionDownBy = Math.max(1, h / camera);
      if (this.streamKbps && !screen) {
        p.encodings[0]!.maxBitrate = Math.min(p.encodings[0]!.maxBitrate, this.streamKbps * 1000);
        // What a host passes on ("<peer>/cam") arrived at this size already. Its track doesn't know its height before
        // the first frame, so scaling it here could halve it twice.
        p.encodings[0]!.scaleResolutionDownBy = s.label.includes("/") ? 1 : Math.max(1, h / FORWARDED);
      }
      (p as RTCRtpSendParameters & { degradationPreference?: string }).degradationPreference = screen ? "maintain-resolution" : "balanced";
      await sender.setParameters(p);
    } catch {
      /* parameters not yet negotiated; the next replaceTrack sets them */
    }
  }

  /** Handles a signal from the other side after every one before it. */
  receive(sig: LegSignal): Promise<void> {
    this.inbox = this.inbox.then(() => this.handle(sig)).catch(() => {}); // one bad signal doesn't stop the rest
    return this.inbox;
  }

  private async handle(sig: LegSignal) {
    if (this.closed) return;
    if (sig.reset !== undefined) {
      if (sig.reset > this.generation) {
        this.generation = sig.reset;
        this.rebuild(false);
      }
      return;
    }
    if (sig.video) {
      this.theirs = sig.video;
      for (const s of this.sending.values()) if (s.kind === "video") {
        await s.transceiver.sender.replaceTrack(this.sent(s.track, s.kind));
        await this.tune(s);
      }
      return;
    }
    if (sig.ask) {
      this.asked = true;
      this.give();
      return;
    }
    if (sig.go) {
      clearTimeout(this.asking);
      this.asking = undefined;
      if (this.pc.signalingState === "stable") await this.offer();
      return;
    }
    if (sig.labels) {
      for (const [mid, label] of Object.entries(sig.labels)) {
        this.labels.set(mid, label);
        const t = this.pendingTracks.get(mid);
        if (t) {
          this.pendingTracks.delete(mid);
          this.ev.track(label, t);
        }
      }
    }
    const pc = this.pc;
    try {
      if (sig.description) {
        const d = sig.description;
        const ready = !this.makingOffer && (pc.signalingState === "stable" || this.srdAnswerPending);
        const collision = d.type === "offer" && !ready;
        this.ignoreOffer = !this.polite && collision;
        if (this.ignoreOffer) return;
        if (d.type === "offer") {
          clearTimeout(this.given); // the turn is used
          this.given = undefined;
        }
        this.srdAnswerPending = d.type === "answer";
        await pc.setRemoteDescription(d);
        this.srdAnswerPending = false;
        if (pc === this.pc) this.exchanged = true;
        if (d.type === "offer") {
          await pc.setLocalDescription();
          this.ev.signal({ description: pc.localDescription!.toJSON(), labels: this.ownLabels() });
        }
        // A track whose label came with this description.
        for (const t of pc.getTransceivers()) {
          const mid = t.mid ?? "";
          const label = this.labels.get(mid);
          const pending = this.pendingTracks.get(mid);
          if (label && pending) {
            this.pendingTracks.delete(mid);
            this.ev.track(label, pending);
          }
        }
      } else if (sig.candidate !== undefined) {
        try {
          await pc.addIceCandidate(sig.candidate ?? undefined);
        } catch (e) {
          if (!this.ignoreOffer) throw e;
        }
      }
    } catch {
      /* a description that a newer one replaced; negotiation continues */
    }
  }

  private watch() {
    const s = this.pc.connectionState;
    clearTimeout(this.repairTimer);
    if (s === "connected") {
      clearTimeout(this.rebuildTimer);
      this.rebuildTimer = undefined;
      this.failures = 0;
      if (this.mine !== "auto") this.ev.signal({ video: this.mine }); // also what was asked before the other side could hear it
      return;
    }
    if (s === "disconnected" || s === "failed") {
      this.ev.quiet();
      if (!this.polite) this.repairTimer = setTimeout(() => this.restart(), s === "failed" ? 0 : 3000);
      if (!this.rebuildTimer) {
        this.rebuildTimer = setTimeout(() => {
          this.rebuildTimer = undefined;
          if (this.pc.connectionState !== "connected") this.rebuild(true);
        }, 12_000);
      }
    }
  }

  private restart() {
    if (this.closed || this.pc.connectionState === "connected") return;
    this.reconnects++;
    this.pc.restartIce();
  }

  /** Starts over with a new connection; the impolite side tells the other to do the same. */
  private rebuild(initiate: boolean) {
    if (this.closed) return;
    if (initiate) {
      this.failures++;
      if (this.failures > 2) {
        this.ev.broken();
        return;
      }
      if (this.polite) return; // the other side starts it
      this.generation++;
      this.ev.signal({ reset: this.generation });
    }
    this.reconnects++;
    const old = this.pc;
    for (const label of this.labels.values()) this.ev.track(label, null);
    this.labels.clear();
    this.pendingTracks.clear();
    this.build();
    old.close();
  }

  stats(): Promise<LegStats> {
    return this.meter.read(this.pc);
  }

  close() {
    this.closed = true;
    clearInterval(this.beat);
    clearTimeout(this.repairTimer);
    clearTimeout(this.rebuildTimer);
    clearTimeout(this.asking);
    clearTimeout(this.given);
    this.pc.close();
  }
}
