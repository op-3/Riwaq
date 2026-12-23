import type { Watch } from "./limits";
import type { LegStats } from "./stats";
import type { Mode } from "./types";

export type Source = "mic" | "cam" | "screen" | "screenAudio";
export const kindOf = (s: Source): "audio" | "video" => (s === "mic" || s === "screenAudio" ? "audio" : "video");

export interface TransportEvents {
  track(peer: string, source: Source, track: MediaStreamTrack | null): void;
  signal(to: string, data: unknown): void;
  /** Direct mode: these participants could not be reached at all, even through the relay. */
  broken(peers: string[]): void;
  /** Audio level per participant, 0..1, about every 250 ms; the server mode reports active speakers instead. */
  speaking(levels: Record<string, number>): void;
  /** The transport itself failed (server mode: could not connect). */
  failed(reason: string): void;
  /** Server mode: the media server has not answered for a while; Meet checks it and moves the meeting if it is gone. */
  serverDown(): void;
  /** A peer-to-peer connection hears nothing: the signaling socket should check that it still works. */
  quiet(): void;
}

export interface Measured {
  /** One entry per connection: per person (direct), to or from the host (host mode), or the server. */
  legs: Record<string, LegStats>;
  serverMode: boolean;
  reconnects: number;
}

export interface Transport {
  readonly mode: Mode;
  /** Everyone in the room now, without this participant. */
  setPeers(ids: string[]): void;
  setLocal(source: Source, track: MediaStreamTrack | null): Promise<void>;
  signal(from: string, data: unknown): void;
  /** Ask for a participant's video at a size (server mode subscribes accordingly); null when not shown. */
  want(peer: string, source: Source, size: { width: number; height: number } | null): void;
  /** What this person receives: less, or no video at all, to spare their connection. Nobody else gets less. */
  watch(w: Watch): void;
  measure(): Promise<Measured>;
  close(): void;
}
