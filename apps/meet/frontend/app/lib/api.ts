import type { Limits } from "../media/limits";
import { createClient } from "@riwaq/api-client";
import type { AppLink } from "@riwaq/ui";

/** Meet's public path: "/meet/" on a shared domain, "/" on its own. */
export const base = import.meta.env.BASE_URL;

// Several requests fail together when a session ends: only the first redirect counts.
let leaving = false;
if (typeof window !== "undefined") addEventListener("pageshow", () => { leaving = false; });

export function signIn(next?: string) {
  if (leaving) return;
  leaving = true;
  const to = next ?? location.pathname.slice(base.length - 1) + location.search;
  location.assign(`${base}auth/login?${new URLSearchParams({ next: to, lang: document.documentElement.lang })}`);
}

export const api = createClient(`${base}api/v1`, () => signIn());

/** A meeting's door works for people who are not signed in (guests): a 401 there is an answer, not a redirect. */
export const door = createClient(`${base}api/v1/join`, () => {});

/** A new ticket for a supervisor's page whose connection broke. */
export const watchAgain = createClient(`${base}api/v1/watch`, () => {});

export async function signOut() {
  const res = await fetch(`${base}auth/logout`, { method: "POST", credentials: "same-origin", headers: { "X-Riwaq-Request": "1" } });
  const body = (await res.json().catch(() => null)) as { redirect?: string } | null;
  location.assign(body?.redirect ?? base);
}

export type Mode = "direct" | "host" | "sfu";

export type Me = {
  id: string; firstName: string; name: string; email: string; lang: string; photoVersion: number; portal: string;
  /** The other apps this person may open now. */
  apps: AppLink[];
  organization: { nameEn: string; nameAr: string };
  may: { create: boolean; record: boolean };
  rules: {
    guests: boolean; linkJoin: "org_and_guests" | "org" | "invited"; e2ee: "off" | "available" | "required"; maxMinutes: number;
    maxPeople: number; repeatMonths: number; captions: boolean; modes: Mode[]; organizerChoosesMode: boolean;
  };
};

export type Settings = {
  share: "everyone" | "hosts"; chat: "everyone" | "hosts" | "off"; reactions: boolean; mutedOnJoin: boolean;
  record: boolean; captions: boolean; breakout: boolean; mode?: "auto" | Mode;
};

export type Repeat = { freq: "daily" | "weekly" | "monthly"; interval?: number; days?: number[]; until?: string; count?: number };

export type Access = "invited_and_guests" | "organization" | "invited";
export type WaitingRoom = "off" | "guests" | "everyone";
export type Role = "organizer" | "cohost" | "member" | "none";

export type Person = { id: string; userId?: string; email?: string; name: string; role: "cohost" | "member"; response: string; guest: boolean };

export type Live = { since: string; people: number; locked: boolean };

export type Meeting = {
  id: string; code: string; link: string; kind: "instant" | "scheduled"; title: string; description: string;
  organizerId: string; organizerName: string; startsAt: string | null; minutes: number; timeZone: string; repeat: Repeat | null;
  access: Access; waitingRoom: WaitingRoom; e2ee: boolean; settings: Settings; cancelled: boolean; version: number;
  you: Role; response?: string; canEdit: boolean; people: Person[]; live?: Live;
};

export type Occurrence = {
  meetingId: string; code: string; link: string; title: string; start: string; end: string; timeZone: string; series: boolean;
  original: string; moved: boolean; organizerName: string; you: Role; response?: string; e2ee: boolean; people: number;
  version: number; live?: Live;
};

export type Past = {
  sessionId: string; meetingId: string; title: string; code: string; kind: string; started: string; ended: string | null;
  reason: string; people: number; peak: number; e2ee: boolean; organizer: boolean;
};

export type Attended = { name: string; userId?: string; role: string; guest: boolean; joined: string; left: string | null; seconds: number };

export type SessionChatLine = { name: string; text: string; at: string; mine: boolean; guest: boolean };

export type InviteIn = { userId?: string; email?: string; role?: "member" | "cohost" };

export type MeetingInput = {
  kind?: "instant" | "scheduled"; title: string; description?: string; startsAt?: string | null; minutes?: number; timeZone?: string;
  repeat?: Repeat | null; access?: Access; waitingRoom?: WaitingRoom; e2ee?: boolean; settings?: Settings; invite?: InviteIn[];
  remove?: string[]; notify?: boolean; version?: number; occurrence?: string | null;
};

export type Found = { id: string; name: string; email?: string; detail?: string; photoVersion?: number };

export type Preferences = {
  cameraOff: boolean; micOff: boolean; mirror: boolean; layout: "auto" | "speaker" | "grid"; hideSelf: boolean;
  captionsLang: string; noiseFilter: boolean; blur: boolean; dataSaver: boolean;
};

/** What the pre-join page learns at the door. */
export type Door = {
  code: string; meetingId?: string; title?: string; organizerName?: string; startsAt?: string; minutes?: number; timeZone?: string;
  e2ee: boolean; as: "organizer" | "cohost" | "member" | "guest" | "signed_out";
  name?: string; state: "open" | "waiting_room" | "waiting_host" | "sign_in" | "refused";
  reason?: "not_found" | "cancelled" | "ended" | "guests_not_allowed" | "invited_only" | "no_access" | "locked" | "full" | "removed";
  guests: boolean; people: number; present?: string[]; settings: Settings;
  /** Present when the meeting can be recorded: who may start it, and the organization's rules for the file. */
  recording?: { hosts: boolean; me: boolean; access: "meeting" | "organizer" | "organization"; months: number };
  /** The organization's limits on what each device sends, and what it may do with the picture and sound. */
  media?: Limits & { noise: boolean; backgrounds: boolean };
  /** Live captions can be turned on in this meeting now. */
  captions: boolean;
};

/** A recording as Meet lists it; the file itself is opened in Drive, which decides again. */
export type Recording = {
  id: string; meetingId: string; sessionId?: string; title: string; part: number;
  state: "starting" | "recording" | "processing" | "completed" | "failed" | "unavailable";
  reason?: string; startedAt: string; endedAt?: string; durationMs?: number; size?: number;
  startedBy?: string; owner: string; mine: boolean; open?: string; retry?: boolean;
};

/** The organizer's Drive space, for the dialog that starts a recording. hours: none before any recording is saved. */
export type RecordingSpace = { used: number; quota: number | null; organizationFull: boolean; hours: number | null };

/** A code typed or pasted: 9 digits, or a meeting link. Returns ddd-ddd-ddd, or "" when it isn't one. */
export function cleanCode(typed: string): string {
  let s = typed.trim();
  const slash = s.lastIndexOf("/");
  if (slash >= 0) s = s.slice(slash + 1);
  s = s.split(/[?#]/)[0]!;
  const digits = s.replace(/[\s-]/g, "");
  return /^[0-9]{9}$/.test(digits) ? `${digits.slice(0, 3)}-${digits.slice(3, 6)}-${digits.slice(6)}` : "";
}

export const doorURL = (code: string) => `${base}api/v1/join/${code}`;
export const liveURL = (ticket: string) => `${location.protocol === "https:" ? "wss" : "ws"}://${location.host}${base}api/v1/live?ticket=${encodeURIComponent(ticket)}`;
