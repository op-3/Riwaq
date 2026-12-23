// End-to-end encryption of a meeting: this page's keys, and what it seals so that only the other people's pages can
// open it. Nothing here is a cipher or protocol of our own:
//   - each page makes a key pair for one visit; the private key can't be exported and dies with the page;
//   - messages to one person are sealed with HPKE (RFC 9180) in its authenticated mode, by the sender's key pair;
//   - media through the media server is encrypted frame by frame (AES-GCM) by livekit-client's own worker, with a key
//     per sender that this file makes, hands out sealed, and replaces whenever someone joins or leaves;
//   - direct and host-device media is DTLS-SRTP between the devices; the descriptions that carry its fingerprints
//     are sealed, so Meet's server can't put itself in between;
//   - chat uses AES-GCM with a key derived (HKDF) from the sender's.
// Meet's server introduces the public keys to each other. If it lied, the security code would differ between the
// people it lied to: comparing the code is what shows that nobody is in between.

import { Aes128Gcm, CipherSuite, DhkemP256HkdfSha256, HkdfSha256 } from "@hpke/core";
import type { PeerView } from "./types";

const suite = new CipherSuite({ kem: new DhkemP256HkdfSha256(), kdf: new HkdfSha256(), aead: new Aes128Gcm() });
const text = new TextEncoder();
const VERSION = "riwaq-meet-e2ee-1";
const INFO = text.encode(VERSION).buffer;
const RING = 16; // key numbers wrap at 16, as in livekit-client's key ring
const TOGETHER = 250; // ms: several people joining or leaving at once make one new key
const SWITCH = 500; // ms for a new media key to reach everyone before it is used

type Sealed = { s: number; e: string; d: string };
type SealedChat = { i: number; n: string; d: string };
type KeyMessage = { i: number; k: string; ask?: boolean };
type Kind = "signal" | "key";

export const b64 = (b: ArrayBuffer | Uint8Array) => {
  const u = b instanceof Uint8Array ? b : new Uint8Array(b);
  let s = "";
  for (const x of u) s += String.fromCharCode(x);
  return btoa(s);
};
const unb64 = (s: string) => Uint8Array.from(atob(s), (c) => c.charCodeAt(0));

/** The security code: 8 groups of 5 digits from everyone's public keys, the same for all when nobody is in between. */
export async function securityCode(room: string, keys: string[]): Promise<string> {
  const h = new Uint8Array(await crypto.subtle.digest("SHA-512", text.encode(JSON.stringify([VERSION, room, [...keys].sort()]))));
  return Array.from({ length: 8 }, (_, g) => {
    let n = 0;
    for (let i = 0; i < 5; i++) n = n * 256 + h[g * 5 + i]!;
    return String(n % 100000).padStart(5, "0");
  }).join(" ");
}

export interface SecrecyEvents {
  send(m: object): void;
  /** A media key to use, for `peer` (or this page): given to the media server connection's worker. */
  mediaKey(peer: string, raw: Uint8Array, index: number): void;
  code(code: string): void;
}

interface Other {
  key: string;
  imported?: Promise<CryptoKey>;
  heard: number; // the last number opened from them: older ones are replays
  said: number; // the last chat number
  ring: (Uint8Array | undefined)[];
  latest?: number;
}

export class Secrecy {
  publicKey = "";
  private pair!: CryptoKeyPair;
  private self = "";
  private others = new Map<string, Other>();
  private mine: { index: number; raw: Uint8Array }[] = []; // newest last; the media key in use is the last switched to
  private inUse?: { index: number; raw: Uint8Array };
  private counter = 0;
  private chats = 0;
  private timer?: ReturnType<typeof setTimeout>;
  private switching?: ReturnType<typeof setTimeout>;
  // Sealing and opening take time: one queue each way keeps the order they were asked in.
  private outbox: Promise<unknown> = Promise.resolve();
  private inbox: Promise<unknown> = Promise.resolve();
  private closed = false;

  constructor(private room: string, private ev: SecrecyEvents) {}

  async init() {
    this.pair = await crypto.subtle.generateKey({ name: "ECDH", namedCurve: "P-256" }, false, ["deriveBits"]);
    this.publicKey = b64(await crypto.subtle.exportKey("raw", this.pair.publicKey));
  }

  /**
   * Who is in the room now. False when someone has no key or another key than before: the server is not telling the
   * truth, and the visit must end. `back`: this page's connection was lost, so keys may have been missed both ways.
   */
  setPeers(self: string, peers: PeerView[], back = false): boolean {
    this.self = self;
    for (const p of peers) {
      const known = this.others.get(p.id);
      if (!p.key || p.key === this.publicKey || (known && known.key !== p.key)) return false;
    }
    const ids = new Set(peers.map((p) => p.id));
    let changed = !this.mine.length;
    for (const id of [...this.others.keys()]) if (!ids.has(id)) { this.others.delete(id); changed = true; }
    for (const p of peers) {
      if (this.others.has(p.id)) continue;
      this.others.set(p.id, { key: p.key!, heard: 0, said: 0, ring: [] });
      changed = true;
    }
    if (changed) {
      void securityCode(this.room, [this.publicKey, ...peers.map((p) => p.key!)]).then((c) => { if (!this.closed) this.ev.code(c); });
    }
    if (!this.mine.length || back) this.renew(back);
    else if (changed && !this.timer) this.timer = setTimeout(() => this.renew(false), TOGETHER);
    return true;
  }

  /** Every media key known now, for a new connection to the media server; one's own last. */
  mediaKeys() {
    for (const [id, o] of this.others) o.ring.forEach((raw, i) => raw && i !== o.latest && this.ev.mediaKey(id, raw, i));
    for (const [id, o] of this.others) if (o.latest !== undefined) this.ev.mediaKey(id, o.ring[o.latest]!, o.latest);
    if (this.inUse) this.ev.mediaKey(this.self, this.inUse.raw, this.inUse.index);
  }

  /** A new key of one's own: who left can't use it, and who just came never had the one before. */
  private renew(ask: boolean) {
    clearTimeout(this.timer);
    this.timer = undefined;
    const last = this.mine.at(-1);
    const next = { index: last ? (last.index + 1) % RING : 0, raw: crypto.getRandomValues(new Uint8Array(32)) };
    this.mine = [...this.mine.slice(-(RING - 1)), next];
    this.give([...this.others.keys()], ask);
    const take = () => {
      this.switching = undefined;
      this.inUse = next;
      if (!this.closed) this.ev.mediaKey(this.self, next.raw, next.index);
    };
    clearTimeout(this.switching);
    if (this.inUse) this.switching = setTimeout(take, SWITCH);
    else take();
  }

  private give(ids: string[], ask = false) {
    const k = this.mine.at(-1)!;
    const m: KeyMessage = { i: k.index, k: b64(k.raw), ...(ask ? { ask } : {}) };
    this.later(async () => {
      const keys: Record<string, Sealed> = {};
      for (const id of ids) if (this.others.has(id)) keys[id] = await this.seal(id, "key", m);
      if (Object.keys(keys).length) this.ev.send({ t: "keys", keys });
    });
  }

  private later(f: () => Promise<void>) {
    this.outbox = this.outbox.then(() => (this.closed ? undefined : f())).catch(() => {});
  }

  private theirKey(o: Other) {
    return (o.imported ??= suite.kem.deserializePublicKey(unb64(o.key).buffer));
  }

  private aad(from: string, to: string, kind: Kind, seq: number) {
    return text.encode(JSON.stringify([this.room, from, to, kind, seq])).buffer;
  }

  private async seal(to: string, kind: Kind, data: unknown): Promise<Sealed> {
    const o = this.others.get(to)!;
    const s = ++this.counter;
    const r = await suite.seal({ recipientPublicKey: await this.theirKey(o), senderKey: this.pair, info: INFO },
      text.encode(JSON.stringify(data)).buffer, this.aad(this.self, to, kind, s));
    return { s, e: b64(r.enc), d: b64(r.ct) };
  }

  private async unseal(from: string, kind: Kind, m: Sealed): Promise<unknown> {
    const o = this.others.get(from);
    if (!o || !(m.s > o.heard)) throw new Error("not from the meeting, or not new");
    const plain = await suite.open({ recipientKey: this.pair, senderPublicKey: await this.theirKey(o), enc: unb64(m.e).buffer, info: INFO },
      unb64(m.d).buffer, this.aad(from, this.self, kind, m.s));
    o.heard = m.s;
    return JSON.parse(new TextDecoder().decode(plain));
  }

  /** Seals a connection message (description, candidate) for one person. */
  signal(to: string, epoch: number, data: unknown) {
    this.later(async () => {
      if (this.others.has(to)) this.ev.send({ t: "signal", to, epoch, data: await this.seal(to, "signal", { epoch, data }) });
    });
  }

  /** Opens one; `then` runs in the order they came, and never for a message that was changed, replayed or made up. */
  openSignal(from: string, epoch: number, m: unknown, then: (data: unknown) => void) {
    this.inOrder(async () => {
      const v = (await this.unseal(from, "signal", m as Sealed)) as { epoch: number; data: unknown };
      if (v.epoch === epoch) then(v.data);
    });
  }

  openKey(from: string, m: unknown) {
    this.inOrder(async () => {
      const v = (await this.unseal(from, "key", m as Sealed)) as KeyMessage;
      const raw = unb64(v.k);
      const o = this.others.get(from);
      if (!o || raw.length !== 32 || !Number.isInteger(v.i) || v.i < 0 || v.i >= RING) return;
      o.ring[v.i] = raw;
      o.latest = v.i;
      this.ev.mediaKey(from, raw, v.i);
      if (v.ask) this.give([from]);
    });
  }

  private inOrder(f: () => Promise<void>) {
    this.inbox = this.inbox.then(() => (this.closed ? undefined : f())).catch(() => {}); // what can't be opened is dropped
  }

  private async chatKey(raw: Uint8Array) {
    const k = await crypto.subtle.importKey("raw", raw as BufferSource, "HKDF", false, ["deriveKey"]);
    return crypto.subtle.deriveKey({ name: "HKDF", hash: "SHA-256", salt: new Uint8Array(), info: text.encode(`${VERSION} chat`) }, k,
      { name: "AES-GCM", length: 128 }, false, ["encrypt", "decrypt"]);
  }

  private chatAAD(from: string, index: number) {
    return text.encode(JSON.stringify([this.room, from, "chat", index]));
  }

  chat(message: string) {
    this.later(async () => {
      const k = this.mine.at(-1)!;
      const iv = crypto.getRandomValues(new Uint8Array(12));
      const d = await crypto.subtle.encrypt({ name: "AES-GCM", iv, additionalData: this.chatAAD(this.self, k.index) }, await this.chatKey(k.raw),
        text.encode(JSON.stringify({ c: ++this.chats, text: message })));
      this.ev.send({ t: "chat", sealed: { i: k.index, n: b64(iv), d: b64(d) } satisfies SealedChat });
    });
  }

  /** Opens a chat message; `then` gets undefined when this page has no key for it. A replayed one is dropped. */
  openChat(from: string, m: unknown, then: (text?: string) => void) {
    this.inOrder(async () => {
      const { i, n, d } = m as SealedChat;
      const o = this.others.get(from);
      const raw = from === this.self ? this.mine.find((k) => k.index === i)?.raw : o?.ring[i];
      let v: { c: number; text: string };
      try {
        const plain = await crypto.subtle.decrypt({ name: "AES-GCM", iv: unb64(n), additionalData: this.chatAAD(from, i) }, await this.chatKey(raw!), unb64(d));
        v = JSON.parse(new TextDecoder().decode(plain));
      } catch {
        return then(undefined);
      }
      if (o) {
        if (!(v.c > o.said)) return;
        o.said = v.c;
      }
      then(String(v.text));
    });
  }

  close() {
    this.closed = true;
    clearTimeout(this.timer);
    clearTimeout(this.switching);
    this.others.clear();
    this.mine = [];
    this.inUse = undefined;
  }
}
