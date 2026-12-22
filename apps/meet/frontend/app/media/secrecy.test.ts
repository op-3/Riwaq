import { expect, test } from "vitest";
import { guarded } from "./sealed-media";
import { Secrecy } from "./secrecy";
import type { PeerView } from "./types";

type Wire = { t: string; from: string; to?: string; epoch?: number; data?: unknown; keys?: Record<string, unknown>; sealed?: unknown };

/** The server, as far as secrecy sees it: passes messages on, and keeps a copy of everything it saw. */
class Relay {
  people = new Map<string, Person>();
  seen: Wire[] = [];
  view(id: string): PeerView {
    return { id, name: id, role: "member", guest: false, media: { mic: false, cam: false, screen: false }, joined: 0, key: this.people.get(id)!.s.publicKey };
  }
  others(id: string) { return [...this.people.keys()].filter((x) => x !== id).map((x) => this.view(x)); }
  tell(back?: string) { for (const [id, p] of this.people) p.ok = p.s.setPeers(id, this.others(id), id === back); }
  pass(m: Wire) {
    this.seen.push(m);
    if (m.t === "keys") for (const [to, k] of Object.entries(m.keys!)) this.people.get(to)?.s.openKey(m.from, k);
    if (m.t === "signal") { const p = this.people.get(m.to!)!; p.s.openSignal(m.from, m.epoch!, m.data, (d) => p.signals.push(d)); }
    if (m.t === "chat") for (const p of this.people.values()) p.s.openChat(m.from, m.sealed, (t) => p.chat.push(t));
  }
  async join(id: string) {
    const p = new Person(id, this);
    await p.s.init();
    this.people.set(id, p);
    this.tell();
    return p;
  }
}
class Person {
  signals: unknown[] = [];
  chat: (string | undefined)[] = [];
  keys = new Map<string, Map<number, string>>();
  code = "";
  ok = true;
  s: Secrecy;
  constructor(readonly id: string, relay: Relay, room = "abc/0") {
    this.s = new Secrecy(room, {
      send: (m) => relay.pass({ ...(m as Wire), from: id }),
      mediaKey: (peer, raw, i) => { if (!this.keys.has(peer)) this.keys.set(peer, new Map()); this.keys.get(peer)!.set(i, Buffer.from(raw).toString("hex")); },
      code: (c) => (this.code = c),
    });
  }
}
const settle = () => new Promise((r) => setTimeout(r, 1000)); // past gathering joins and switching keys

test.concurrent("everyone gets everyone's media key, and the server sees none of them", async () => {
  const relay = new Relay();
  const [a, b, c] = [await relay.join("a"), await relay.join("b"), await relay.join("c")];
  await settle();
  for (const from of [a, b, c]) {
    const own = from.keys.get(from.id)!;
    const [index, raw] = [...own].at(-1)!;
    for (const to of [a, b, c]) expect(to.keys.get(from.id)?.get(index)).toBe(raw);
    const all = JSON.stringify(relay.seen);
    for (const k of own.values()) expect(all).not.toContain(Buffer.from(k, "hex").toString("base64").slice(0, 40));
  }
});

test.concurrent("someone who leaves can't open what is sent afterwards; someone new has no key from before", async () => {
  const relay = new Relay();
  const a = await relay.join("a"), b = await relay.join("b");
  await settle();
  const before = new Set(a.keys.get("a")!.values());
  relay.people.delete("b");
  relay.tell();
  const c = await relay.join("c");
  await settle();
  const after = [...a.keys.get("a")!].at(-1)![1];
  expect(before.has(after)).toBe(false);
  expect([...b.keys.get("a")!.values()]).not.toContain(after);
  for (const k of c.keys.get("a")!.values()) expect(before.has(k)).toBe(false);
});

test.concurrent("connection messages arrive in order, unreadable to the server", async () => {
  const relay = new Relay();
  const a = await relay.join("a"), b = await relay.join("b");
  for (let i = 0; i < 20; i++) a.s.signal("b", 1, { description: { sdp: `fingerprint-${i}` } });
  await settle();
  expect(b.signals.map((x) => (x as { description: { sdp: string } }).description.sdp)).toEqual(Array.from({ length: 20 }, (_, i) => `fingerprint-${i}`));
  expect(JSON.stringify(relay.seen)).not.toContain("fingerprint");
});

test.concurrent("changed, replayed, redirected and made-up messages are dropped", async () => {
  const relay = new Relay();
  const a = await relay.join("a"), b = await relay.join("b"), c = await relay.join("c");
  a.s.signal("b", 1, "real");
  await settle();
  const m = relay.seen.find((x) => x.t === "signal")!;
  const got: unknown[] = [];
  const then = (d: unknown) => got.push(d);
  const sealed = m.data as { s: number; e: string; d: string };
  b.s.openSignal("a", 1, sealed, then); // replayed
  b.s.openSignal("a", 1, { ...sealed, s: 99 }, then); // replayed under a new number
  b.s.openSignal("c", 1, { ...sealed, s: 99 }, then); // as if from someone else
  c.s.openSignal("a", 1, { ...sealed, s: 99 }, then); // sent to someone else
  b.s.openSignal("a", 1, "in clear", then);
  b.s.openSignal("nobody", 1, sealed, then);
  b.s.openKey("a", { ...sealed, s: 99 }); // as another kind of message
  await settle();
  expect(got).toEqual([]);
  expect(b.signals).toEqual(["real"]);
  a.s.signal("b", 1, "still works");
  await settle();
  expect(b.signals).toEqual(["real", "still works"]);
});

test.concurrent("a message sealed for one connection is not used for another", async () => {
  const relay = new Relay();
  const a = await relay.join("a"), b = await relay.join("b");
  a.s.signal("b", 1, "old");
  await settle();
  const got: unknown[] = [];
  const x = relay.people.get("b")!;
  relay.people.delete("b"); // hold the next one back, as a server could
  relay.people.set("b", { ...x, s: { openSignal: () => {}, openKey: () => {}, close: () => {}, publicKey: x.s.publicKey } } as unknown as Person);
  a.s.signal("b", 1, "held back");
  await settle();
  b.s.openSignal("a", 2, relay.seen.filter((m) => m.t === "signal").at(-1)!.data, (d) => got.push(d));
  await settle();
  expect(got).toEqual([]);
});

test.concurrent("chat is readable in the meeting only, and not twice", async () => {
  const relay = new Relay();
  const a = await relay.join("a"), b = await relay.join("b");
  await settle();
  a.s.chat("مرحبا, the budget is 5000");
  await settle();
  expect(a.chat).toEqual(["مرحبا, the budget is 5000"]);
  expect(b.chat).toEqual(["مرحبا, the budget is 5000"]);
  const m = relay.seen.find((x) => x.t === "chat")!;
  expect(JSON.stringify(m)).not.toContain("budget");
  b.s.openChat("a", m.sealed, (t) => b.chat.push(t)); // replayed
  await settle();
  expect(b.chat).toHaveLength(1);
  const c = await relay.join("c");
  c.s.openChat("a", m.sealed, (t) => c.chat.push(t)); // from before they came
  await settle();
  expect(c.chat).toEqual([undefined]);
});

test.concurrent("the security code is the same for everyone, and differs when a server sits in between", async () => {
  const relay = new Relay();
  const a = await relay.join("a"), b = await relay.join("b");
  await settle();
  expect(a.code).toMatch(/^(\d{5} ){7}\d{5}$/);
  expect(b.code).toBe(a.code);
  // The server gives each its own key instead of the other's.
  const evil = new Secrecy("abc/0", { send: () => {}, mediaKey: () => {}, code: () => {} });
  await evil.init();
  const x = new Person("x", relay), y = new Person("y", relay);
  await x.s.init();
  await y.s.init();
  x.s.setPeers("x", [{ ...relay.view("a"), id: "y", key: evil.publicKey }]);
  y.s.setPeers("y", [{ ...relay.view("a"), id: "x", key: evil.publicKey }]);
  await settle();
  expect(x.code).not.toBe(y.code);
  for (const s of [x.s, y.s, evil]) s.close();
});

test.concurrent("a key that is missing, changes or is one's own ends the visit", async () => {
  const relay = new Relay();
  const a = await relay.join("a"), b = await relay.join("b"), c = await relay.join("c");
  expect([a.ok, b.ok, c.ok]).toEqual([true, true, true]);
  const v = relay.view("b");
  expect(a.s.setPeers("a", [{ ...v, key: undefined }])).toBe(false);
  expect(a.s.setPeers("a", [{ ...v, key: c.s.publicKey }])).toBe(false);
  expect(a.s.setPeers("a", [{ ...v, key: a.s.publicKey }])).toBe(false);
});

test.concurrent("after a lost connection, keys missed both ways are made up for", async () => {
  const relay = new Relay();
  const a = await relay.join("a"), b = await relay.join("b");
  await settle();
  // b is away while someone comes: b misses a's new key, and a misses nothing of b's.
  const pass = relay.pass.bind(relay);
  relay.pass = (m) => { if (m.t === "keys") { const { b: _, ...keys } = m.keys!; pass({ ...m, keys }); } else pass(m); };
  await relay.join("c");
  await settle();
  relay.pass = pass;
  const now = () => [...a.keys.get("a")!].at(-1)!;
  expect(b.keys.get("a")!.get(now()[0])).not.toBe(now()[1]);
  relay.tell("b");
  await settle();
  expect(b.keys.get("a")!.get(now()[0])).toBe(now()[1]);
  const mine = [...b.keys.get("b")!].at(-1)!;
  expect(a.keys.get("b")!.get(mine[0])).toBe(mine[1]);
});

test("the media worker is never told to let anything through in clear", () => {
  expect(guarded({ kind: "setSifTrailer", data: {} })).toBeNull();
  expect(guarded({ kind: "enable", data: { local: true, enabled: false } })).toBeNull();
  expect(guarded({ kind: "enable", data: { local: true, enabled: true } })).not.toBeNull();
  for (const kind of ["decode", "setEncrypted", "updateCodec"]) expect(guarded({ kind, data: { encrypted: false } })?.data?.encrypted).toBe(true);
});
