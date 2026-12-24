import { createClient } from "@riwaq/api-client";
import type { AppLink } from "@riwaq/ui";

/** Drive's public path: "/drive/" on a shared domain, "/" on its own. */
export const base = import.meta.env.BASE_URL;

// Several requests fail together when a session ends: only the first redirect counts.
let leaving = false;
if (typeof window !== "undefined") addEventListener("pageshow", () => { leaving = false; });

export function signIn() {
  if (leaving) return;
  leaving = true;
  const next = location.pathname.slice(base.length - 1) + location.search;
  location.assign(`${base}auth/login?${new URLSearchParams({ next, lang: document.documentElement.lang })}`);
}

export const api = createClient(`${base}api/v1`, () => signIn());

export async function signOut() {
  const res = await fetch(`${base}auth/logout`, { method: "POST", credentials: "same-origin", headers: { "X-Riwaq-Request": "1" } });
  const body = (await res.json().catch(() => null)) as { redirect?: string } | null;
  location.assign(body?.redirect ?? base);
}

/** Where a file is downloaded from: the browser follows it with the session cookie, the server sends it as a download. */
export const contentURL = (id: string, version?: string) => `${base}api/v1/items/${id}/content${version ? `?version=${version}` : ""}`;
/** What a preview shows: only for the page's own image, player or PDF viewer; opened directly it downloads. */
export const showURL = (id: string, version?: string) => `${base}api/v1/items/${id}/show${version ? `?version=${version}` : ""}`;
export type PreviewInfo = {
  versionId: string; kind: "image" | "pdf" | "video" | "audio" | "text" | "office" | "none";
  state: "ready" | "pending" | "failed" | "unavailable" | "none" | "locked"; reason?: "too_large" | "unsupported" | "timeout" | "failed" | Lock;
};
export const archiveURL = (ids: string[]) => `${base}api/v1/archive?ids=${ids.join(",")}`;

export type Me = {
  id: string; firstName: string; name: string; email: string; lang: string; photoVersion: number; portal: string;
  /** The other apps this person may open now. */
  apps: AppLink[];
  organization: { nameEn: string; nameAr: string };
  /** The organization's policy for links: whether people outside may be given one, and for how many days at most (0: no limit). */
  links: { outside: boolean; days: number; password: boolean; download: boolean };
  types: string[];
  limits: { maxFileBytes: number; blocked: string[] | null; trashDays: number; partSize: number; versionDays: number; versionsKept: number };
};

export type Person = { id: string; name: string };

export type Item = {
  id: string; kind: "folder" | "file"; name: string; spaceId: string; parentId: string | null; parentName: string | null;
  size: number; mime: string; owner: Person; createdAt: string; modifiedAt: string; modifiedBy: Person;
  trashedAt?: string; versionId?: string; favorite: boolean;
  role: "viewer" | "contributor" | "editor" | "manager" | "owner";
  /** Why its contents can't be opened now: the malware scan. */
  locked?: Lock;
};
export type Lock = "quarantined" | "scan_pending" | "scan_failed";

export type Page = { items: Item[]; next: string };

/**
 * An item with where it is. The path starts at the top of the drive when `whole`, otherwise at the highest folder the
 * person may open; the drive's name is given only to its members.
 */
export type Details = Item & {
  path: { id: string; name: string }[]; whole: boolean; children: number | null;
  space: { id: string; kind: "personal" | "shared"; name: string };
};

export type Role = Item["role"];
/** The roles that can be given, weakest first. Owner is never given; it moves with "Give ownership". */
export const GIVEN: Exclude<Role, "owner">[] = ["viewer", "contributor", "editor", "manager"];

export type Principal = { kind: "person" | "group"; id: string };

/** One line of who has access. A person or group the directory no longer lists has known false and no name. */
export type Grant = Principal & {
  name: string; email?: string; detail?: string; members?: number; known: boolean;
  role: Role | "none"; until: string | null; inherited: boolean; from?: { id: string; name: string };
};

export type LinkView = { audience: "organization" | "outside"; download: boolean; expiresAt: string | null; hasPassword: boolean; token?: string; createdBy: Person };

export type AccessRequest = { id: string; item: { id: string; name: string }; kind: "file" | "folder"; requester: Grant; message: string; createdAt: string };

export type Access = {
  role: Role; owner: Grant | null; drive: { id: string; name: string; members: number } | null;
  grants: Grant[]; link: LinkView | null; requests: AccessRequest[];
};

export type Found = Principal & { name: string; email?: string; detail?: string; members?: number };

export type Drive = {
  id: string; name: string; description: string; quotaBytes: number | null; usedBytes: number; members: number;
  role: Role; createdAt: string; createdBy: Person;
};

export type Member = Grant & { addedAt: string; addedBy: Person };

export type Shared = Item & { sharedBy: Person; sharedAt: string };

/** The address of a file's link, to copy and send. */
export const linkAddress = (token: string) => `${location.origin}${base}l/${token}`;

export type Version = { id: string; n: number; size: number; sha256: string; parts: number; createdAt: string; author: Person; current: boolean };

export type Event = { id: number; at: string; actor: Person; action: string; name: string; data: Record<string, unknown>; itemId?: string };

export type Storage = {
  quota: number | null; used: number; reserved: number; current: number; versions: number; trash: number;
  largest: Item[]; organizationFull: boolean;
};

export type Result = { id: string; ok: boolean; code?: string };

/** Whether to offer changes (rename, move, trash). Only a hint: the server decides on every request, and refuses a contributor what they did not add. */
export const canEdit = (it: Item) => it.role !== "viewer";
