// Network quality of one participant, from the statistics of their own connections.
// Thresholds and timing follow what was measured on real calls (see the media test harness): a single bad second is
// not shown, recovery is shown only once it lasts, and a person is told about their own network only when every
// connection they have is bad; a problem on one leg belongs to the other side or the relay.

export type Level = "good" | "fair" | "poor" | "lost";
export type Cause = "local" | "remote" | "device" | "server" | "relay" | "";

export interface LegSample {
  peer: string;
  connected: boolean;
  rttMs: number; // round trip, 0 when unknown
  lossPct: number; // packets lost of those expected, over the last interval, received direction
  recvKbps: number;
  relayed: boolean;
  // what the other side reports about its own network, when it does
  theirs?: Level;
}

export interface Sample {
  at: number; // ms
  legs: LegSample[];
  sendKbps: number;
  availableSendKbps: number; // the congestion controller's estimate, 0 when unknown
  limited: "none" | "cpu" | "bandwidth" | "other";
  serverMode: boolean; // all legs go to a media server
}

export function levelOf(rttMs: number, lossPct: number, kbps: number, connected: boolean): Level {
  if (!connected) return "lost";
  if (lossPct >= 10 || rttMs >= 600) return "poor";
  if (lossPct >= 3 || rttMs >= 300) return "fair";
  if (kbps > 0 && kbps < 150) return "fair";
  return "good";
}

const rankOf: Record<Level, number> = { good: 0, fair: 1, poor: 2, lost: 3 };

/** What one sample says, before hysteresis. */
export function judge(s: Sample): { level: Level; cause: Cause } {
  if (s.legs.length === 0) return { level: "good", cause: "" };
  const levels = s.legs.map((l) => levelOf(l.rttMs, l.lossPct, l.recvKbps, l.connected));
  const worst = levels.reduce((a, b) => (rankOf[b] > rankOf[a] ? b : a), "good" as Level);
  const best = levels.reduce((a, b) => (rankOf[b] < rankOf[a] ? b : a), "lost" as Level);
  if (s.limited === "cpu" && worst === "good") return { level: "fair", cause: "device" };
  if (worst === "good") return { level: "good", cause: "" };
  // Every leg bad: the cause is this side (or the server, when there is only the server).
  if (rankOf[best] >= rankOf.fair) {
    if (s.serverMode) {
      // One connection to the server: the server is to blame only if the server says so; the page can't tell, so
      // it is this network unless sending works and the estimate is healthy.
      const sendOk = s.availableSendKbps >= 1000 && s.limited !== "bandwidth";
      return { level: best, cause: sendOk && rankOf[best] <= rankOf.fair ? "server" : "local" };
    }
    const allRelayed = s.legs.every((l) => l.relayed);
    return { level: best, cause: allRelayed ? "relay" : "local" };
  }
  // Some legs fine, some not: the other side of those legs, unless they say they are fine, then the path.
  const bad = s.legs.filter((_, i) => rankOf[levels[i]!] >= rankOf.fair);
  const theirFault = bad.every((l) => l.theirs && rankOf[l.theirs] >= rankOf.fair);
  return { level: "good", cause: theirFault ? "remote" : bad.every((l) => l.relayed) ? "relay" : "remote" };
}

/** Hysteresis: worse after 3 s, better after 8 s, at most one change every 5 s; lost and back at once. */
export class Indicator {
  level: Level = "good";
  cause: Cause = "";
  private since = 0;
  private candidate: Level = "good";
  private candidateSince = 0;
  private changed = -Infinity;

  push(s: Sample): { level: Level; cause: Cause; changed: boolean } {
    const j = judge(s);
    if (j.level !== this.candidate) {
      this.candidate = j.level;
      this.candidateSince = s.at;
    }
    let changed = false;
    const worse = rankOf[this.candidate] > rankOf[this.level];
    const held = s.at - this.candidateSince;
    // Losing the connection and getting it back are shown at once; other changes wait to be sure.
    const now = this.candidate === "lost" || this.level === "lost";
    if (this.candidate !== this.level && (now || s.at - this.changed >= 5000 && held >= (worse ? 3000 : 8000))) {
      this.level = this.candidate;
      this.changed = s.at;
      this.since = s.at;
      changed = true;
    }
    const cause = this.level === "good" ? (j.level === "good" ? j.cause : "") : j.cause;
    if (cause !== this.cause) changed = true;
    this.cause = cause;
    return { level: this.level, cause: this.cause, changed };
  }

  get stableFor(): number {
    return this.since;
  }
}
