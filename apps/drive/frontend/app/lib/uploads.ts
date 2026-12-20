import { useSyncExternalStore } from "react";
import { ApiError } from "@riwaq/api-client";
import { api, base, signIn } from "./api";

/**
 * The upload manager. Files go up in parts of the size the server gives, each with its SHA-256, which the server's
 * store checks. A part that fails is sent again; a lost connection pauses everything until the browser is online.
 * An upload the server has started survives a reload: its record is kept here, and choosing the same file again
 * carries on from the parts the server has, after checking that they are the same file's.
 */

export type State = "waiting" | "running" | "paused" | "offline" | "conflict" | "done" | "failed" | "cancelled" | "lost";

export type Task = {
  id: string;
  name: string;
  size: number;
  folderId: string | null;
  folderName: string | null;
  spaceId?: string | null; // a Shared Drive, for its top, where there is no folder
  file: File | null; // null after a reload, until the file is chosen again
  state: State;
  sent: number;
  error?: string; // the server's code: quota_exceeded, file_too_large, blocked_type, name_taken, ...
  suggestion?: string;
  uploadId?: string;
  conflict?: "rename" | "version";
  replaceId?: string; // a new version of this file
  itemId?: string;
};

type Saved = { id: string; uploadId: string; name: string; size: number; folderId: string | null; folderName: string | null; spaceId?: string | null };

const KEY = "riwaq.drive.uploads";
const CONCURRENT = 3;
const RETRIES = 4;

let tasks: Task[] = [];
const listeners = new Set<() => void>();
const finished = new Set<(t: Task) => void>();
const running = new Map<string, XMLHttpRequest | null>();
// Bytes per moment, for the speed shown.
let samples: { at: number; sent: number }[] = [];

function emit() {
  tasks = [...tasks];
  for (const l of listeners) l();
  save();
}

function save() {
  if (typeof localStorage === "undefined") return;
  const keep: Saved[] = tasks
    .filter((t) => t.uploadId && !["done", "cancelled", "failed"].includes(t.state))
    .map(({ id, uploadId, name, size, folderId, folderName, spaceId }) => ({ id, uploadId: uploadId!, name, size, folderId, folderName, spaceId }));
  localStorage.setItem(KEY, JSON.stringify(keep));
}

function update(id: string, patch: Partial<Task>) {
  tasks = tasks.map((t) => (t.id === id ? { ...t, ...patch } : t));
  emit();
}

const get = (id: string) => tasks.find((t) => t.id === id);

export const uploads = {
  subscribe(l: () => void) { listeners.add(l); return () => listeners.delete(l); },
  snapshot: () => tasks,
  /** Called with each file that finished, so that the page showing its folder can show it. */
  onFinished(f: (t: Task) => void) { finished.add(f); return () => finished.delete(f); },

  /** Adds files to the queue. A file the organization's limits refuse is shown as failed at once (the server checks again). */
  add(files: { file: File; folderId: string | null; folderName: string | null; spaceId?: string | null; replaceId?: string }[], refuse?: (f: File) => string | undefined) {
    for (const f of files) {
      const error = refuse?.(f.file);
      tasks.push({ id: crypto.randomUUID(), name: f.file.name, size: f.file.size, folderId: f.folderId, folderName: f.folderName, spaceId: f.spaceId,
        replaceId: f.replaceId, file: error ? null : f.file, state: error ? "failed" : "waiting", sent: 0, error });
    }
    emit();
    pump();
  },

  pause(id: string) {
    running.get(id)?.abort();
    update(id, { state: "paused" });
  },
  resume(id: string) {
    const t = get(id);
    if (t && (t.state === "paused" || t.state === "offline" || t.state === "failed")) {
      update(id, { state: "waiting", error: undefined });
      pump();
    }
  },
  pauseAll() { for (const t of tasks) if (t.state === "running" || t.state === "waiting") uploads.pause(t.id); },
  resumeAll() { for (const t of tasks) if (t.state === "paused" || t.state === "offline") uploads.resume(t.id); },

  async cancel(id: string) {
    const t = get(id);
    running.get(id)?.abort();
    update(id, { state: "cancelled" });
    if (t?.uploadId) await api.delete(`/uploads/${t.uploadId}`).catch(() => {}); // an upload already gone is cleaned up by the server
  },

  /** The person's answer to a name already used: keep both, or a new version of the file there. */
  choose(id: string, conflict: "rename" | "version") {
    update(id, { conflict, state: "waiting", error: undefined });
    pump();
  },

  /** A file chosen again after a reload, for an upload the server still has. */
  async reattach(id: string, file: File) {
    const t = get(id);
    if (!t || file.size !== t.size || file.name !== t.name) return false;
    update(id, { file, state: "waiting", error: undefined });
    pump();
    return true;
  },

  clearFinished() {
    tasks = tasks.filter((t) => !["done", "cancelled"].includes(t.state));
    emit();
  },

  /** Uploads the server still has from before a reload, which wait for their file. */
  async recover() {
    if (typeof localStorage === "undefined" || tasks.length) return;
    let saved: Saved[] = [];
    try { saved = JSON.parse(localStorage.getItem(KEY) ?? "[]"); } catch { /* nothing to recover */ }
    if (!saved.length) return;
    const open = await api.get<{ items: { id: string }[] }>("/uploads").catch(() => null);
    if (!open) return;
    const alive = new Set(open.items.map((u) => u.id));
    tasks = saved.filter((s) => alive.has(s.uploadId)).map((s) => ({ ...s, file: null, state: "lost" as const, sent: 0 }));
    emit();
  },

  /** Speed in bytes a second over the last few seconds, null when nothing is moving. */
  speed() {
    const now = performance.now();
    samples = samples.filter((s) => now - s.at < 5000);
    if (samples.length < 2) return null;
    const first = samples[0]!, last = samples[samples.length - 1]!;
    const secs = (last.at - first.at) / 1000;
    return secs > 0.5 ? (last.sent - first.sent) / secs : null;
  },
};

let total = 0;
function moved(n: number) {
  total += n;
  samples.push({ at: performance.now(), sent: total });
}

if (typeof window !== "undefined") {
  addEventListener("online", () => { for (const t of tasks) if (t.state === "offline") uploads.resume(t.id); });
  addEventListener("beforeunload", (e) => { if (tasks.some((t) => t.state === "running")) e.preventDefault(); });
}

export function useUploads() {
  return useSyncExternalStore(uploads.subscribe, uploads.snapshot, () => tasks);
}

function pump() {
  const active = tasks.filter((t) => t.state === "running").length;
  for (const t of tasks.filter((t) => t.state === "waiting" && t.file).slice(0, Math.max(0, CONCURRENT - active))) {
    update(t.id, { state: "running" });
    void run(t.id);
  }
}

type View = { id: string; parts: number; partSize: number; received: number[]; sums: string[] };

async function sha256(blob: Blob) {
  const digest = await crypto.subtle.digest("SHA-256", await blob.arrayBuffer());
  return btoa(String.fromCharCode(...new Uint8Array(digest)));
}

async function run(id: string) {
  try {
    let t = get(id)!;
    let view: View;
    if (!t.uploadId) {
      view = await api.post<View>("/uploads", { folderId: t.folderId, spaceId: t.folderId ? undefined : t.spaceId ?? undefined, replaceId: t.replaceId, name: t.name, size: t.size, conflict: t.conflict ?? "fail" });
      update(id, { uploadId: view.id });
    } else {
      view = await api.get<View>(`/uploads/${t.uploadId}`);
      // After a reload the file was chosen again: the parts the server has must be this file's.
      for (const [i, n] of view.received.entries()) {
        const part = t.file!.slice((n - 1) * view.partSize, n * view.partSize);
        if ((await sha256(part)) !== view.sums[i]) {
          await api.delete(`/uploads/${t.uploadId}`).catch(() => {});
          update(id, { uploadId: undefined, sent: 0 });
          return void run(id);
        }
      }
    }
    const have = new Set(view.received);
    let sent = [...have].reduce((s, n) => s + Math.min(view.partSize, t.size - (n - 1) * view.partSize), 0);
    update(id, { sent });
    for (let n = 1; n <= view.parts; n++) {
      if (have.has(n)) continue;
      const part = t.file!.slice((n - 1) * view.partSize, n * view.partSize);
      await sendPart(id, view.id, n, part, (k) => { update(id, { sent: sent + k }); });
      sent += part.size;
      moved(part.size);
      t = get(id)!;
      if (t.state !== "running") return;
    }
    const item = await api.post<{ id: string }>(`/uploads/${view.id}/complete`);
    update(id, { state: "done", sent: t.size, itemId: item.id, file: null });
    for (const f of finished) f(get(id)!);
  } catch (err) {
    const t = get(id);
    if (!t || t.state === "paused" || t.state === "cancelled") return;
    if (err instanceof ApiError) {
      if (err.code === "name_taken") update(id, { state: "conflict", suggestion: err.problem.fields?.suggestion, uploadId: undefined });
      else if (err.status === 404 && t.uploadId) update(id, { state: "failed", error: "expired", uploadId: undefined });
      else update(id, { state: "failed", error: err.code });
    } else {
      update(id, { state: navigator.onLine ? "failed" : "offline", error: navigator.onLine ? "network" : undefined });
    }
  } finally {
    running.delete(id);
    pump();
  }
}

/** Sends one part, again after a failure of the network or the server, waiting longer each time. */
async function sendPart(id: string, upload: string, n: number, part: Blob, progress: (bytes: number) => void) {
  const sum = await sha256(part);
  for (let attempt = 0; ; attempt++) {
    try {
      return await put(id, upload, n, part, sum, progress);
    } catch (err) {
      const retry = !(err instanceof ApiError) || err.status >= 500 || err.code === "checksum_mismatch";
      if (!retry || attempt >= RETRIES || get(id)?.state !== "running") throw err;
      if (!navigator.onLine) throw err;
      await new Promise((r) => setTimeout(r, 1000 * 2 ** attempt));
    }
  }
}

function put(id: string, upload: string, n: number, part: Blob, sum: string, progress: (bytes: number) => void) {
  return new Promise<void>((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    running.set(id, xhr);
    xhr.open("PUT", `${base}api/v1/uploads/${upload}/parts/${n}`);
    xhr.setRequestHeader("X-Riwaq-Request", "1");
    xhr.setRequestHeader("X-Riwaq-Checksum", sum);
    xhr.upload.onprogress = (e) => progress(e.loaded);
    xhr.onload = () => {
      if (xhr.status === 204) return resolve();
      if (xhr.status === 401) signIn();
      let problem = { title: xhr.statusText, status: xhr.status, code: "unexpected" };
      try { problem = JSON.parse(xhr.responseText); } catch { /* not a problem body */ }
      reject(new ApiError(problem));
    };
    xhr.onerror = () => reject(new TypeError("network"));
    xhr.onabort = () => reject(new DOMException("aborted", "AbortError"));
    xhr.send(part);
  });
}
