// The live connection to Meet: one WebSocket that carries signaling, the meeting's state and its collaboration.
// It is opened with a ticket the API issues right before (never a session or token in the address) and comes back
// by itself after a network change, as the same participant, while the server still keeps the place (30 s).

import type { Caps, ServerMessage } from "./types";

export type SignalState = "connecting" | "open" | "reconnecting" | "closed";

export interface SignalOptions {
  /** Returns a fresh WebSocket address with a one-use ticket. */
  ticket: () => Promise<string>;
  caps: () => Caps;
  onMessage: (m: ServerMessage) => void;
  onState: (s: SignalState, reason?: string) => void;
  /** How long to keep trying after the connection drops, in ms. */
  giveUpAfter?: number;
}

// The reasons the server gives when it closes for good; no reconnecting after these.
const final = new Set(["left", "removed", "ended", "replaced", "meeting_ended", "host_left_for_good", "denied", "locked", "full",
  "ended_by_host", "ended_by_admin", "time_limit", "moved", "breakout_closed", "no_e2ee", "no_access", "signed_out",
  "time", "stopped", "not_allowed", "server_lost"]);

// The heartbeat: a ping every BEAT; a socket silent for SILENT is replaced.
const BEAT = 2000;
const SILENT = 5000;
// How long an explicit check waits for the server's answer.
const ANSWER = 1500;

export class Signal {
  private ws?: WebSocket;
  private heard = 0;
  private checking = false;
  private received = 0;
  private beat?: ReturnType<typeof setInterval>;
  private resume = "";
  private closed = false;
  private lostAt = 0;
  private attempt = 0;
  private queue: string[] = [];
  state: SignalState = "connecting";

  constructor(private o: SignalOptions) {}

  start() {
    void this.open();
  }

  send(m: object) {
    const s = JSON.stringify(m);
    if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(s);
    else if (this.queue.length < 50) this.queue.push(s);
  }

  /** Sends speech for live captions: dropped, not queued, when the connection is down or behind (it is live). */
  sendBinary(b: ArrayBuffer) {
    if (this.ws?.readyState === WebSocket.OPEN && this.ws.bufferedAmount < 64 * 1024) this.ws.send(b);
  }

  /** Closes for good. `last` is the final message: leaving, or moving to a breakout room (which keeps one's place). */
  close(last: object = { t: "leave" }) {
    this.closed = true;
    clearInterval(this.beat);
    this.setState("closed");
    try {
      this.ws?.send(JSON.stringify(last));
    } catch {
      /* already closing */
    }
    this.ws?.close(1000);
  }

  /** Asks the server for an answer now, and replaces the socket if none comes soon: a media connection went quiet. */
  check() {
    const ws = this.ws;
    if (!ws || ws.readyState !== WebSocket.OPEN || this.checking) return;
    this.checking = true;
    const before = this.received;
    ws.send('{"t":"ping"}');
    setTimeout(() => {
      this.checking = false;
      if (this.ws === ws && this.received === before) this.drop(ws);
    }, ANSWER);
  }

  private drop(ws: WebSocket) {
    clearInterval(this.beat);
    this.ws = undefined;
    ws.close();
    this.retry();
  }

  private setState(s: SignalState, reason?: string) {
    this.state = s;
    this.o.onState(s, reason);
  }

  private async open() {
    if (this.closed) return;
    let url: string;
    try {
      url = await this.o.ticket();
    } catch (e) {
      // The API refused (no longer allowed in, meeting ended): that is final, and the reason is the server's.
      const code = (e as { code?: string }).code;
      if (code && code !== "unavailable" && code !== "network") {
        this.closed = true;
        this.setState("closed", code);
        return;
      }
      return this.retry();
    }
    const ws = new WebSocket(url);
    this.ws = ws;
    this.heard = Date.now();
    clearInterval(this.beat);
    // A socket that goes quiet is dropped for a new one: after an outage, what TCP still holds for the old one arrives
    // only on its next retry, seconds later, and a connection that never opens would otherwise wait as long.
    let tick = Date.now();
    this.beat = setInterval(() => {
      if (this.ws !== ws) return clearInterval(this.beat);
      const now = Date.now();
      // A background tab's timers can run late; silence counts only from a tick that ran on time.
      if (now - tick > SILENT) this.heard = now;
      tick = now;
      if (now - this.heard > SILENT) this.drop(ws);
      else if (ws.readyState === WebSocket.OPEN) ws.send('{"t":"ping"}');
    }, BEAT);
    ws.onopen = () => {
      this.heard = Date.now();
      ws.send(JSON.stringify({ t: "hello", caps: this.o.caps(), resume: this.resume }));
      this.attempt = 0;
      this.lostAt = 0;
      this.setState("open");
      for (const s of this.queue.splice(0)) ws.send(s);
    };
    ws.onmessage = (e) => {
      this.heard = Date.now();
      this.received++;
      let m: ServerMessage;
      try {
        m = JSON.parse(e.data as string);
      } catch {
        return;
      }
      // Someone in the waiting room keeps their place across a reconnection, as someone in the meeting does.
      if ((m.t === "welcome" || m.t === "waiting") && m.resume) this.resume = m.resume;
      this.o.onMessage(m);
    };
    ws.onclose = (e) => {
      if (this.ws !== ws) return;
      if (this.closed) return;
      if (final.has(e.reason)) {
        this.closed = true;
        this.setState("closed", e.reason);
        return;
      }
      this.retry();
    };
  }

  private retry() {
    if (this.closed) return;
    if (!this.lostAt) this.lostAt = Date.now();
    if (Date.now() - this.lostAt > (this.o.giveUpAfter ?? 30_000)) {
      this.closed = true;
      this.setState("closed", "connection_lost");
      return;
    }
    this.setState("reconnecting");
    const wait = Math.min(4000, 250 * 2 ** this.attempt++) * (0.75 + Math.random() / 2);
    setTimeout(() => void this.open(), wait);
  }

  /** After the browser says the network came back, try at once instead of waiting for the backoff. */
  nudge() {
    if (this.state === "reconnecting") {
      this.attempt = 0;
      void this.open();
    }
  }
}
