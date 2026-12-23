import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { Engine, type EngineState } from "./engine";

let sent: string[];
const sockets: Socket[] = [];
class Socket {
  static OPEN = 1;
  readyState = 1;
  onopen?: () => void;
  onmessage?: (e: { data: string }) => void;
  constructor() { sockets.push(this); queueMicrotask(() => this.onopen?.()); }
  send(m: string) { sent.push(JSON.parse(m).t); }
  close() {}
}
beforeEach(() => { sent = []; vi.stubGlobal("WebSocket", Socket); });
afterEach(() => vi.unstubAllGlobals());

// Closing the connection called stop again, without end: nobody could leave (found in the browser test).
test.each([["leave", "left", "leave"], ["back", "moved", "back"], ["moveTo", "moved", "move"]] as const)("%s ends once and tells the server", async (how, reason, message) => {
  const seen: EngineState[] = [];
  const e = new Engine({ ticket: async () => "ws://meet.test/live", onChange: (s) => seen.push(s) });
  e.start();
  await new Promise((r) => setTimeout(r, 10));
  if (how === "moveTo") e.moveTo(1); else e[how]();
  e.leave(); // the page going away afterwards changes nothing
  expect(seen.filter((s) => s.status === "ended" || s.status === "failed").map((s) => [s.status, s.reason])).toEqual([["ended", reason]]);
  expect(sent.filter((t) => t !== "hello" && t !== "ping")).toEqual([message]);
});

// Updates about oneself were dropped: a raised hand never showed as raised, and a new co-host got no controls.
test("what changes about oneself reaches the page", async () => {
  let now: EngineState | undefined;
  const e = new Engine({ ticket: async () => "ws://meet.test/live", onChange: (s) => { now = s; } });
  e.start();
  await new Promise((r) => setTimeout(r, 10));
  const me = { id: "me", name: "Noura", role: "member", guest: false, media: { mic: false, cam: false, screen: false }, joined: 1 };
  const say = (m: object) => sockets.at(-1)!.onmessage!({ data: JSON.stringify(m) });
  say({ t: "welcome", self: me, peers: [{ ...me, id: "other" }] });
  say({ t: "peer", peer: { ...me, role: "cohost", hand: 5 } });
  expect(now!.self).toMatchObject({ role: "cohost", hand: 5 });
  expect(now!.peers.map((p) => [p.id, p.role])).toEqual([["other", "member"]]);
  say({ t: "peer", peer: { ...me, role: "cohost" } });
  expect(now!.self!.hand).toBeUndefined();
  e.leave();
});
