import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Signal } from "./signal";

class FakeSocket {
  static all: FakeSocket[] = [];
  static OPEN = 1;
  readyState = 0;
  sent: string[] = [];
  closed = false;
  onopen?: () => void;
  onmessage?: (e: { data: string }) => void;
  onclose?: (e: { reason: string }) => void;
  constructor(readonly url: string) { FakeSocket.all.push(this); }
  send(s: string) { this.sent.push(s); }
  close() { this.closed = true; }
  open() { this.readyState = 1; this.onopen?.(); }
  receive(m: object) { this.onmessage?.({ data: JSON.stringify(m) }); }
}

describe("signal heartbeat", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    FakeSocket.all = [];
    vi.stubGlobal("WebSocket", FakeSocket);
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  const start = async () => {
    const states: string[] = [];
    const s = new Signal({ ticket: async () => "wss://x/live?ticket=t", caps: () => ({}) as never, onMessage: () => {}, onState: (v) => states.push(v) });
    s.start();
    await vi.advanceTimersByTimeAsync(0);
    return { s, states };
  };

  it("pings while the server answers, and keeps the socket", async () => {
    await start();
    const ws = FakeSocket.all[0]!;
    ws.open();
    for (let i = 0; i < 10; i++) {
      await vi.advanceTimersByTimeAsync(2000);
      ws.receive({ t: "pong" });
    }
    expect(ws.sent.filter((m) => m === '{"t":"ping"}').length).toBe(10);
    expect(ws.closed).toBe(false);
    expect(FakeSocket.all).toHaveLength(1);
  });

  it("replaces a socket that goes silent, resuming as the same participant", async () => {
    const { states } = await start();
    const ws = FakeSocket.all[0]!;
    ws.open();
    ws.receive({ t: "welcome", resume: "r1" });
    await vi.advanceTimersByTimeAsync(6100);
    expect(ws.closed).toBe(true);
    expect(states).toContain("reconnecting");
    await vi.advanceTimersByTimeAsync(500);
    const next = FakeSocket.all[1]!;
    expect(next).toBeDefined();
    next.open();
    expect(JSON.parse(next.sent[0]!)).toMatchObject({ t: "hello", resume: "r1" });
  });

  it("gives up on a connection that never opens and tries again", async () => {
    await start();
    await vi.advanceTimersByTimeAsync(6100);
    expect(FakeSocket.all[0]!.closed).toBe(true);
    await vi.advanceTimersByTimeAsync(500);
    expect(FakeSocket.all).toHaveLength(2);
  });

  it("checks at once when asked, and replaces the socket if the server doesn't answer", async () => {
    const { s } = await start();
    const ws = FakeSocket.all[0]!;
    ws.open();
    s.check();
    expect(ws.sent.at(-1)).toBe('{"t":"ping"}');
    await vi.advanceTimersByTimeAsync(1600);
    expect(ws.closed).toBe(true);
  });

  it("keeps the socket when the server answers a check", async () => {
    const { s } = await start();
    const ws = FakeSocket.all[0]!;
    ws.open();
    s.check();
    await vi.advanceTimersByTimeAsync(100);
    ws.receive({ t: "pong" });
    await vi.advanceTimersByTimeAsync(1500);
    expect(ws.closed).toBe(false);
  });

  it("does not count a late timer in a background tab as silence", async () => {
    await start();
    const ws = FakeSocket.all[0]!;
    ws.open();
    // Every timer runs 8 s late at once, as in a throttled tab; the server was not silent for 8 s of real listening.
    vi.setSystemTime(Date.now() + 8000);
    await vi.advanceTimersByTimeAsync(2000);
    expect(ws.closed).toBe(false);
  });
});
