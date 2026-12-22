import { ApiError } from "@riwaq/api-client";

export type Mode = "direct" | "host" | "sfu";
export type Quality = "good" | "fair" | "poor" | "lost";

export type MeetPolicy = {
  creators: "everyone" | "groups"; creatorGroups: string[]; linkJoin: "org_and_guests" | "org" | "invited"; startWithoutHost: boolean; repeatMonths: number;
  guests: boolean; guestsWait: boolean; orgWaitingRoom: "organizer" | "always" | "never"; guestChat: boolean; guestShare: boolean; guestRecordings: boolean;
  recording: boolean; recorders: "hosts" | "hosts_and_groups" | "groups"; recorderGroups: string[]; recordingAccess: "meeting" | "organizer" | "organization"; recordingMonths: number; recordingLinks: boolean;
  share: "everyone" | "hosts"; chat: "everyone" | "hosts" | "off"; reactions: boolean; maxMinutes: number; maxPeople: number;
  e2ee: "off" | "available" | "required"; e2eeGroups: string[];
  captions: boolean; captionLangs: string[]; captionPeople: "everyone" | "members";
};
export type MeetMedia = {
  allowed: Mode[]; default: "auto" | Mode; organizerChooses: boolean; directMax: number; hostMax: number;
  hostMinCores: number; hostMinUplinkKbps: number; hostStreamKbps: number; hostOnBattery: boolean; hostMobile: boolean;
  cameraHeight: number; screenHeight: number; screenFps: number; simulcast: boolean; audioFirst: boolean; maxUploadKbps: number; noiseReduction: boolean; backgroundsBlur: boolean;
};
export type MeetSettings = { policy: MeetPolicy; media: MeetMedia };

export type Running = {
  meetingId: string; title: string; since: string; people: number; waiting: number; locked: boolean; e2ee: boolean; mode: Mode | "none"; organizer: string; organizerId: string; departmentId?: string;
  guests: number; server?: string; recording: boolean; watched: boolean; measured: number; good: number; poor: number; kbps: number;
};
export type DayCount = { day: string; meetings: number; people: number };
export type RecordingTotals = { kept: number; bytes: number; retiredThisMonth: number; waiting: number; failed: number; running: number; lastSaved?: string };
type ServiceState = "ready" | "down" | "off";
export type Overview = {
  live: Running[]; meetingsToday: number; averageMinutes?: number; days: DayCount[]; modes: Record<string, number>; failures: number; recordings: RecordingTotals;
  services: { recording: ServiceState; drive: ServiceState; captions: ServiceState };
};

export type Usage = { at: string; cpuPct: number; memoryBytes: number; inBps: number; outBps: number };
export type Server = {
  id: string; name: string; url: string; apiUrl: string; apiKey: string; group: string; priority: number; maxPeople: number; state: "active" | "draining" | "maintenance" | "disabled"; metricsUrl: string;
  records: boolean; builtin: boolean; rooms: number; testedAt?: string; test?: { ok: boolean; ms?: number; error?: string };
  health?: { up: boolean; checked: string; since: string; failures: number; rooms: number; people: number; error?: string; usage?: Usage };
};
export type ServerEvent = { id: number; serverId: string; serverName: string; at: string; kind: "down" | "up" | "moved" | "drained" | "state"; data: Record<string, unknown> | null };
export type Activity = { people: { at: string; people: number }[]; events: ServerEvent[] };
export type ServerGroup = { id: string; name: string; networks: string[]; fallback: string | null; others: boolean };
export type Balancing = { how: "closest" | "least" | "fixed"; groups: ServerGroup[] };
export type Relay = { id: string; name: string; urls: string[]; hasSecret: boolean; enabled: boolean; builtin: boolean };
export type RelayResult = { url: string; ok: boolean; ms?: number; error?: string };

export type Report = { quality: Quality; cause?: string; sendKbps: number; recvKbps: number; rttMs: number; lossPct: number; relayed: boolean; width?: number; height?: number; fps?: number };
export type Connected = {
  user?: string; name: string; role: string; guest: boolean; media: { mic: boolean; cam: boolean; screen: boolean }; since: string; away: boolean; hosting: boolean; breakout?: number; reconnects: number; report?: Report;
};
export type MeetingEvent = { at: string; kind: string; name?: string; data: Record<string, unknown> | null };
export type LiveMeeting = Running & { details: { captions: boolean; watched?: { name: string; approver: string; until: number }; people: Connected[] }; events: MeetingEvent[] };

export type Recording = {
  id: string; meetingId: string; title: string; part: number; state: "starting" | "recording" | "processing" | "completed" | "failed" | "unavailable"; reason?: string; startedAt: string; durationMs?: number; size?: number;
  owner: string; ownerId: string; departmentId?: string; retry?: boolean;
};

export type MeetingRow = {
  sessionId: string; meetingId: string; title: string; organizer: string; departmentId?: string; startedAt: string; endedAt?: string; endedReason?: string; minutes: number; people: number; guests: number; peak: number;
  e2ee: boolean; recorded: boolean; mode: string; goodPct?: number;
};
export type MeetReport = {
  from: string; until: string; truncated: boolean;
  meetings: { count: number; minutes: number; averageMinutes: number; people: number; guests: number; encrypted: number; days: DayCount[]; rows: MeetingRow[] };
  attendance: { departmentId: string; people: number; meetings: number; minutes: number }[];
  usage: { modeSeconds: Record<string, number>; features: Record<string, number>; recorded: number; recordingFailures: number };
  quality: {
    goodSeconds: number; fairSeconds: number; poorSeconds: number; relayedSeconds: number; causeSeconds: Record<string, number>; rttMs?: number; lossPct?: number; reconnects: number;
    networks: { network: string; people: number; goodSeconds: number; fairSeconds: number; poorSeconds: number }[]; endedReasons: Record<string, number>;
  };
  servers: { serverId: string; peakHour: string; peakCpuPct: number }[]; serverEvents: ServerEvent[] | null;
};

export type CaptionModel = {
  id: string; name: string; languages: string[]; license: string; licenseUrl: string; ramMB: number; threads: number; wordErrors: Record<string, number> | null; speed: number; files: { name: string; size: number }[]; default: string[];
  state: "absent" | "downloading" | "verifying" | "installed" | "failed" | "unverified" | "outdated"; done: number; error?: string;
};
export type CaptionSettings = { enabled: boolean; models: Record<string, string>; workers: number; threads: number };
export type Captions = {
  settings: CaptionSettings; state: "off" | "no_model" | "starting" | "ready" | "failing"; languages: string[]; workers: Record<string, { up: boolean; restarts: number; error?: string; rssMB: number }[]> | null; streams: number; behind: number;
  delay: { medianMs: number; p90Ms: number; measured: number; pauseMs: number }; host: { cpus: number; memTotalMB: number; memAvailableMB: number; diskFreeMB: number; modelsMB: number; gpu: string }; models: CaptionModel[];
};

export type WatchSettings = { enabled: boolean; minutes: number; departments: string[] };
export type Supervision = { settings: WatchSettings; people: { id: string; name: string; departmentEn: string; departmentAr: string }[]; roleId: string; mayChange: boolean };
export type Watch = {
  id: string; meetingId: string; title: string; organizer: string; requestedName: string; reason: string; minutes: number; state: "requested" | "approved" | "denied" | "cancelled" | "watching" | "ended";
  decidedName: string; decision: string; createdAt: string; decidedAt: string | null; startedAt: string | null; endedAt: string | null; mine: boolean; mayDecide: boolean; until?: string;
};

export type Problem = "meet_absent" | "meet_unreachable";
export type Loaded<T> = { data: T; problem: null } | { data: null; problem: Problem };

/** What Meet answers, or why it can't: it is not installed, or didn't answer. Other errors are thrown. */
export async function fromMeet<T>(load: () => Promise<T>): Promise<Loaded<T>> {
  try {
    return { data: await load(), problem: null };
  } catch (e) {
    if (e instanceof ApiError && (e.code === "meet_absent" || e.code === "meet_unreachable")) return { data: null, problem: e.code };
    throw e;
  }
}

/** Share of each part, in whole percents that add up to 100. */
export function shares(parts: number[]): number[] {
  const all = parts.reduce((a, b) => a + b, 0);
  if (all <= 0) return parts.map(() => 0);
  const exact = parts.map((p) => (p * 100) / all), out = exact.map(Math.floor);
  const rest = 100 - out.reduce((a, b) => a + b, 0);
  const order = exact.map((v, i) => [v - Math.floor(v), i] as const).sort((a, b) => b[0] - a[0] || a[1] - b[1]);
  for (let k = 0; k < rest; k++) out[order[k]![1]]!++;
  return out;
}

/** A meeting's quality from what its people's pages measured. Nobody measured yet: none. */
export const meetingQuality = (m: Pick<Running, "measured" | "good" | "poor">): Quality | null =>
  m.measured === 0 ? null : m.poor * 3 >= m.measured ? "poor" : m.good * 10 >= m.measured * 9 ? "good" : "fair";

export const pctQuality = (pct: number | undefined): Quality | null => (pct === undefined ? null : pct >= 90 ? "good" : pct >= 60 ? "fair" : "poor");

/** A relay's address and ways in, as its form shows them, from the addresses pages use, and back. */
export function relayForm(urls: string[]): { host: string; udp: boolean; tcp: boolean; tls: boolean } {
  const at = (u: string) => u.replace(/^(stuns?|turns?):/, "").replace(/\?.*$/, "");
  const turn = urls.filter((u) => /^turns?:/.test(u));
  return {
    host: at(turn.find((u) => u.startsWith("turn:")) ?? turn[0] ?? urls[0] ?? ""),
    udp: turn.some((u) => u.startsWith("turn:") && !u.includes("transport=tcp")), tcp: turn.some((u) => u.startsWith("turn:") && u.includes("transport=tcp")), tls: turn.some((u) => u.startsWith("turns:")),
  };
}

export function relayUrls(f: { host: string; udp: boolean; tcp: boolean; tls: boolean }): string[] {
  const host = f.host.trim();
  if (!host) return [];
  return [...(f.udp ? [`stun:${host}`, `turn:${host}?transport=udp`] : []), ...(f.tcp ? [`turn:${host}?transport=tcp`] : []), ...(f.tls ? [`turns:${host}?transport=tcp`] : [])];
}
