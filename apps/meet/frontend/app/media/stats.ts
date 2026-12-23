// Reads one RTCPeerConnection's statistics and turns counters into rates between two reads.

export interface LegStats {
  connected: boolean;
  rttMs: number;
  lossPct: number; // received packets lost, this interval
  recvKbps: number;
  sendKbps: number;
  availableSendKbps: number;
  relayed: boolean;
  limited: "none" | "cpu" | "bandwidth" | "other";
  sentWidth: number;
  sentHeight: number;
  sentFps: number;
  recvWidth: number;
  recvHeight: number;
  recvFps: number;
  freezes: number; // new freezes of received video, this interval
  jitterMs: number;
  candidate: string; // local candidate type of the selected pair: host, srflx, prflx, relay
}

interface Counters {
  at: number;
  recvBytes: number;
  sentBytes: number;
  lost: number;
  received: number;
  freezes: number;
}

const empty = (): LegStats => ({
  connected: false, rttMs: 0, lossPct: 0, recvKbps: 0, sendKbps: 0, availableSendKbps: 0, relayed: false, limited: "none",
  sentWidth: 0, sentHeight: 0, sentFps: 0, recvWidth: 0, recvHeight: 0, recvFps: 0, freezes: 0, jitterMs: 0, candidate: "",
});

/** One entry of the browser's report: which fields it has depends on its type and on the browser. */
// eslint-disable-next-line @typescript-eslint/no-explicit-any
type Stat = Record<string, any>;

export class Meter {
  private prev?: Counters;
  constructor(private relayHosts: string[] = []) {}

  async read(pc: RTCPeerConnection): Promise<LegStats> {
    const out = empty();
    out.connected = pc.connectionState === "connected";
    let report: RTCStatsReport;
    try {
      report = await pc.getStats();
    } catch {
      return out;
    }
    const byId = new Map<string, Stat>();
    report.forEach((s) => byId.set(s.id, s));
    // The rate's time span is the reports' own: when read() is late, the time it resumed says nothing.
    const now: Counters = { at: 0, recvBytes: 0, sentBytes: 0, lost: 0, received: 0, freezes: 0 };
    let limited: LegStats["limited"] = "none";
    for (const s of byId.values()) {
      if (s.type === "inbound-rtp" || s.type === "outbound-rtp") now.at = Math.max(now.at, s.timestamp ?? 0);
      switch (s.type) {
        case "transport": {
          const pair = byId.get(s.selectedCandidatePairId);
          if (pair) this.pair(pair, byId, out);
          break;
        }
        case "candidate-pair":
          // Firefox has no transport stats: the nominated, succeeded pair is the selected one.
          if (!out.rttMs && s.nominated && s.state === "succeeded" && s.selected !== false) this.pair(s, byId, out);
          break;
        case "inbound-rtp":
          now.recvBytes += s.bytesReceived ?? 0;
          now.lost += Math.max(0, s.packetsLost ?? 0);
          now.received += s.packetsReceived ?? 0;
          if (s.kind === "video") {
            now.freezes += s.freezeCount ?? 0;
            if ((s.frameHeight ?? 0) > out.recvHeight) {
              out.recvWidth = s.frameWidth ?? 0;
              out.recvHeight = s.frameHeight ?? 0;
              out.recvFps = s.framesPerSecond ?? 0;
            }
          } else if (s.jitter) {
            out.jitterMs = Math.max(out.jitterMs, s.jitter * 1000);
          }
          break;
        case "outbound-rtp":
          now.sentBytes += s.bytesSent ?? 0;
          if (s.kind === "video" && (s.frameHeight ?? 0) > out.sentHeight) {
            out.sentWidth = s.frameWidth ?? 0;
            out.sentHeight = s.frameHeight ?? 0;
            out.sentFps = s.framesPerSecond ?? 0;
          }
          if (s.kind === "video" && s.qualityLimitationReason && s.qualityLimitationReason !== "none" && limited === "none") limited = s.qualityLimitationReason;
          break;
      }
    }
    out.limited = limited;
    const p = this.prev;
    if (p && now.at > p.at) {
      const sec = (now.at - p.at) / 1000;
      out.recvKbps = Math.max(0, ((now.recvBytes - p.recvBytes) * 8) / 1000 / sec);
      out.sendKbps = Math.max(0, ((now.sentBytes - p.sentBytes) * 8) / 1000 / sec);
      const lost = now.lost - p.lost, got = now.received - p.received;
      out.lossPct = lost > 0 && lost + got > 0 ? (lost / (lost + got)) * 100 : 0;
      out.freezes = Math.max(0, now.freezes - p.freezes);
    }
    this.prev = now;
    return out;
  }

  private pair(pair: Stat, byId: Map<string, Stat>, out: LegStats) {
    out.rttMs = (pair.currentRoundTripTime ?? 0) * 1000;
    out.availableSendKbps = (pair.availableOutgoingBitrate ?? 0) / 1000;
    const local = byId.get(pair.localCandidateId), remote = byId.get(pair.remoteCandidateId);
    out.candidate = local?.candidateType ?? "";
    // A relay over TCP or TLS can show as "prflx": the relay's own address tells it apart.
    const relayAddr = (c?: Stat) => !!c && this.relayHosts.includes(c.address ?? c.ip ?? "");
    out.relayed = local?.candidateType === "relay" || remote?.candidateType === "relay" || relayAddr(remote);
  }
}

/** The addresses of the relays named in the ICE servers, to recognize relayed pairs that show as prflx. */
export function relayHosts(ice: RTCIceServer[]): string[] {
  const out: string[] = [];
  for (const s of ice) {
    for (const u of Array.isArray(s.urls) ? s.urls : [s.urls]) {
      const m = /^turns?:(\[[^\]]+\]|[^:?]+)/.exec(u);
      if (m) out.push(m[1]!.replace(/^\[|\]$/g, ""));
    }
  }
  return out;
}
