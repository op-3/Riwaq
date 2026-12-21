// Direct mode: one connection to every other participant. Each connection has its own congestion control, so a
// weak participant lowers only what is sent to and received from them, never what healthy participants exchange.

import { Leg, type LegSignal } from "./leg";
import { Levels } from "./levels";
import type { LegStats } from "./stats";
import { kindOf, type Measured, type Source, type Transport, type TransportEvents } from "./transport";

export class Mesh implements Transport {
  readonly mode = "direct" as const;
  private legs = new Map<string, Leg>();
  private local = new Map<Source, MediaStreamTrack | null>();
  private broken = new Set<string>();
  private levels: Levels;

  constructor(
    private self: string,
    private ice: RTCIceServer[],
    private relayHosts: string[],
    private ev: TransportEvents,
  ) {
    this.levels = new Levels(ev.speaking);
  }

  setPeers(ids: string[]) {
    for (const id of ids) if (!this.legs.has(id)) this.open(id);
    for (const [id, leg] of this.legs) {
      if (!ids.includes(id)) {
        leg.close();
        this.legs.delete(id);
        this.levels.forget(id);
        for (const s of ["mic", "cam", "screen", "screenAudio"] as Source[]) this.ev.track(id, s, null);
      }
    }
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
    }, this.relayHosts);
    this.legs.set(id, leg);
    for (const [source, track] of this.local) if (track) void leg.send(source, track, kindOf(source));
  }

  async setLocal(source: Source, track: MediaStreamTrack | null) {
    this.local.set(source, track);
    await Promise.all([...this.legs.values()].map((l) => l.send(source, track, kindOf(source))));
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
