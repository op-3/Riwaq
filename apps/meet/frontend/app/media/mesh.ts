// Direct mode: one connection to every other participant. Each connection has its own congestion control, so a
// weak participant lowers only what is sent to and received from them, never what healthy participants exchange.

import { Leg, type LegSignal } from "./leg";
import { DEFAULT_LIMITS, divide, type Limits, type Watch } from "./limits";
import { Levels } from "./levels";
import type { LegStats } from "./stats";
import { kindOf, type Measured, type Source, type Transport, type TransportEvents } from "./transport";

export class Mesh implements Transport {
  readonly mode = "direct" as const;
  private legs = new Map<string, Leg>();
  private local = new Map<Source, MediaStreamTrack | null>();
  private broken = new Set<string>();
  private levels: Levels;
  private quality: Watch = "auto";

  constructor(
    private self: string,
    private ice: RTCIceServer[],
    private relayHosts: string[],
    private ev: TransportEvents,
    private limits: Limits = DEFAULT_LIMITS,
  ) {
    this.levels = new Levels(ev.speaking);
  }

  /** One's own upload, shared out over the people it goes to. */
  private bounds(people = this.legs.size) {
    return { ...divide(this.limits.maxUploadKbps, !!this.local.get("screen"), people), audioFirst: this.limits.audioFirst };
  }

  private share() {
    for (const l of this.legs.values()) void l.limit(this.bounds());
  }

  watch(w: Watch) {
    this.quality = w;
    for (const l of this.legs.values()) l.wants(w);
  }

  setPeers(ids: string[]) {
    const before = this.legs.size;
    for (const id of ids) if (!this.legs.has(id)) this.open(id);
    for (const [id, leg] of this.legs) {
      if (!ids.includes(id)) {
        leg.close();
        this.legs.delete(id);
        this.levels.forget(id);
        for (const s of ["mic", "cam", "screen", "screenAudio"] as Source[]) this.ev.track(id, s, null);
      }
    }
    if (this.legs.size !== before) this.share();
  }

  private open(id: string) {
    const leg = new Leg(id, this.self > id, this.ice, {
      signal: (data) => this.ev.signal(id, data),
      track: (label, track) => {
        this.ev.track(id, label as Source, track);
        if (label === "mic") this.levels.watch(id, leg.pc, track);
      },
      state: () => {},
      quiet: () => this.ev.quiet(),
      broken: () => {
        this.broken.add(id);
        this.ev.broken([...this.broken]);
      },
    }, this.relayHosts, undefined, this.bounds(this.legs.size + 1));
    leg.wants(this.quality);
    this.legs.set(id, leg);
    for (const [source, track] of this.local) if (track) void leg.send(source, track, kindOf(source));
  }

  async setLocal(source: Source, track: MediaStreamTrack | null) {
    this.local.set(source, track);
    await Promise.all([...this.legs.values()].map((l) => l.send(source, track, kindOf(source))));
    if (source === "screen") this.share();
  }

  signal(from: string, data: unknown) {
    void this.legs.get(from)?.receive(data as LegSignal);
  }

  want() {
    // Each connection's sender adapts to that connection by itself; there is nothing to subscribe to.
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
  }
}
