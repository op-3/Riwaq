// Host-device mode: one participant's device carries the meeting. Everyone else has one connection, to the host;
// the host receives each person's media and sends it on to every other person.
//
// How it forwards: a browser can't pass encoded packets from one connection to another with a standard API, so
// the host sends the received track itself on each other connection (RTCRtpSender.replaceTrack of a remote track).
// The browser decodes it once and encodes it again for every receiver. That costs the host processor time and
// upload ((n-1)² video streams for n people, see the server's HostNeedKbps), and adds one decode and encode of
// delay, but it works in every browser and keeps one receiver's network from lowering what the others receive:
// each receiver has its own connection and its own encoder adapting to it.
//
// Everyone sends the size that is passed on (leg.ts, FORWARDED): a larger picture would be decoded and scaled down by
// the host for every receiver, and only the host would see it.

import { Leg, type LegSignal } from "./leg";
import { DEFAULT_LIMITS, divide, type Limits, type Watch } from "./limits";
import { Levels } from "./levels";
import type { LegStats } from "./stats";
import { kindOf, type Measured, type Source, type Transport, type TransportEvents } from "./transport";

const sources: Source[] = ["mic", "cam", "screen", "screenAudio"];

export class Hosted implements Transport {
  readonly mode = "host" as const;
  private legs = new Map<string, Leg>();
  private local = new Map<Source, MediaStreamTrack | null>();
  /** Host only: what each member sends, to pass on. */
  private received = new Map<string, Map<Source, MediaStreamTrack>>();
  private levels: Levels;
  private quality: Watch = "auto";

  constructor(
    private self: string,
    private host: string,
    private ice: RTCIceServer[],
    private relayHosts: string[],
    private ev: TransportEvents,
    private streamKbps?: number,
    private limits: Limits = DEFAULT_LIMITS,
  ) {
    this.levels = new Levels(ev.speaking);
  }

  get isHost() {
    return this.self === this.host;
  }

  setPeers(ids: string[]) {
    const want = this.isHost ? ids : ids.includes(this.host) ? [this.host] : [];
    for (const id of want) if (!this.legs.has(id)) this.open(id);
    for (const [id, leg] of this.legs) {
      if (!want.includes(id)) {
        leg.close();
        this.legs.delete(id);
        this.gone(id);
      }
    }
    if (this.isHost) {
      for (const id of [...this.received.keys()]) if (!ids.includes(id)) this.gone(id);
    }
  }

  private gone(id: string) {
    this.levels.forget(id);
    for (const s of sources) this.ev.track(id, s, null);
    if (this.isHost && this.received.delete(id)) {
      for (const leg of this.legs.values()) for (const s of sources) leg.drop(`${id}/${s}`);
    }
  }

  private open(id: string) {
    // The host is never the polite side: its offers carry the forwarded tracks.
    const leg = new Leg(id, !this.isHost, this.ice, {
      signal: (data) => this.ev.signal(id, data),
      track: (label, track) => this.arrived(id, label, track),
      state: () => {},
      quiet: () => this.ev.quiet(),
      broken: () => this.ev.failed(this.isHost ? "member_unreachable" : "host_unreachable"),
    }, this.relayHosts, this.streamKbps, this.bounds());
    if (!this.isHost) leg.wants(this.quality);
    this.legs.set(id, leg);
    for (const [source, track] of this.local) if (track) void leg.send(source, track, kindOf(source));
    if (this.isHost) {
      // A new member receives everyone already here.
      for (const [from, tracks] of this.received) {
        if (from === id) continue;
        for (const [s, t] of tracks) void leg.send(`${from}/${s}`, t, kindOf(s));
      }
    }
  }

  private arrived(leg: string, label: string, track: MediaStreamTrack | null) {
    // A member's leg: "cam" is the host's own; "x/cam" is participant x's, forwarded by the host.
    const [who, source] = label.includes("/") ? (label.split("/") as [string, Source]) : [leg, label as Source];
    if (!sources.includes(source) || who === this.self) return;
    this.ev.track(who, source, track);
    if (source === "mic") {
      const l = this.legs.get(leg);
      if (l) this.levels.watch(who, l.pc, track);
    }
    if (!this.isHost) return;
    let mine = this.received.get(who);
    if (!mine) this.received.set(who, (mine = new Map()));
    if (track) mine.set(source, track);
    else mine.delete(source);
    for (const [id, l] of this.legs) {
      if (id !== who) void l.send(`${who}/${source}`, track, kindOf(source));
    }
  }

  async setLocal(source: Source, track: MediaStreamTrack | null) {
    this.local.set(source, track);
    await Promise.all([...this.legs.values()].map((l) => l.send(source, track, kindOf(source))));
    if (source === "screen") for (const l of this.legs.values()) void l.limit(this.bounds());
  }

  signal(from: string, data: unknown) {
    void this.legs.get(from)?.receive(data as LegSignal);
  }

  want() {}

  watch(w: Watch) {
    this.quality = w;
    // The host's page receives everyone's video to pass it on: asking for less would take it from the others too.
    if (!this.isHost) for (const l of this.legs.values()) l.wants(w);
  }

  /** The host sends for everyone, within the budget the organization set for hosts (streamKbps), not for one person. */
  private bounds() {
    const d = this.isHost ? { camera: Infinity, screen: Infinity } : divide(this.limits.maxUploadKbps, !!this.local.get("screen"));
    return { ...d, audioFirst: this.limits.audioFirst };
  }

  async measure(): Promise<Measured> {
    const legs: Record<string, LegStats> = {};
    let reconnects = 0;
    await Promise.all([...this.legs].map(async ([id, l]) => {
      legs[id] = await l.stats();
      reconnects += l.reconnects;
    }));
    return { legs, serverMode: false, reconnects };
  }

  close() {
    this.levels.stop();
    for (const l of this.legs.values()) l.close();
    this.legs.clear();
    this.received.clear();
  }
}
