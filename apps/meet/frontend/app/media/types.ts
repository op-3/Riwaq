// The live protocol, as apps/meet/backend/internal/live/protocol.go defines it.

export type Mode = "direct" | "host" | "sfu";
export type Role = "host" | "cohost" | "member" | "guest";

export interface Caps {
  browser: string;
  mobile: boolean;
  cores: number;
  uplinkKbps: number;
  reach: "public" | "cone" | "symmetric" | "relay" | "unknown";
  battery: "charging" | "battery" | "unknown";
  forward: boolean;
  e2ee: boolean;
  /** This page's public key, in a meeting encrypted end to end. */
  key?: string;
}

export interface MediaState {
  mic: boolean;
  cam: boolean;
  screen: boolean;
}

export interface PeerView {
  id: string;
  name: string;
  role: Role;
  guest: boolean;
  media: MediaState;
  quality?: "good" | "fair" | "poor" | "lost";
  cause?: string;
  hand?: number;
  joined: number;
  away?: boolean;
  /** Their public key, in a meeting encrypted end to end. */
  key?: string;
}

export interface ModeView {
  epoch: number;
  mode?: Mode;
  reason: string;
  host?: string;
  /** Host mode: what the host sends each video stream at, in kbit/s. */
  streamKbps?: number;
  url?: string;
  token?: string;
  e2ee?: boolean;
}

export interface ServerMessage {
  t: string;
  self?: PeerView;
  resume?: string;
  peers?: PeerView[];
  peer?: PeerView;
  mode?: ModeView;
  ice?: RTCIceServer[];
  id?: string;
  from?: string;
  epoch?: number;
  data?: unknown;
  reason?: string;
  x?: unknown;
}

export interface Report {
  quality: string;
  cause?: string;
  sendKbps: number;
  recvKbps: number;
  rttMs: number;
  lossPct: number;
  relayed: boolean;
  cpu?: string;
  width?: number;
  height?: number;
  fps?: number;
  freezes?: number;
  reconnects?: number;
  legs?: Record<string, { state: string; rttMs: number; lossPct: number; kbps: number; relayed: boolean }>;
}
