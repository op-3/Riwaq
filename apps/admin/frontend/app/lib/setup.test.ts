import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "@riwaq/api-client";
import { setupGone, throughRestarts } from "./setup";

const problem = (status: number) => new ApiError({ title: "", status, code: "x" });

describe("throughRestarts", () => {
  it("waits while the web server restarts, then answers", async () => {
    const fails = [new TypeError("Failed to fetch"), problem(502)];
    let calls = 0;
    const got = await throughRestarts(async () => { calls++; const e = fails.shift(); if (e) throw e; return "state"; }, new AbortController().signal, 1000, 1);
    expect(got).toBe("state");
    expect(calls).toBe(3);
  });
  it("does not wait on an answer from Riwaq itself", async () => {
    let calls = 0;
    await expect(throughRestarts(async () => { calls++; throw problem(410); }, new AbortController().signal, 1000, 1)).rejects.toMatchObject({ status: 410 });
    expect(calls).toBe(1);
  });
  it("gives up after the limit, and when the page stops", async () => {
    await expect(throughRestarts(async () => { throw new TypeError("Failed to fetch"); }, new AbortController().signal, 20, 5)).rejects.toBeInstanceOf(TypeError);
    const stop = new AbortController();
    const p = throughRestarts(async () => { throw problem(503); }, stop.signal, 10_000, 1000);
    stop.abort();
    await expect(p).rejects.toBeDefined();
  });
});

describe("setupGone", () => {
  afterEach(() => vi.unstubAllGlobals());
  it("is true only once the address redirects instead of answering", async () => {
    const answers: Array<() => Response> = [
      () => new Response("{}", { status: 200 }),
      () => { throw new TypeError("Failed to fetch"); },
      () => Object.defineProperty(new Response(null, { status: 200 }), "type", { value: "opaqueredirect" }),
    ];
    const fetch = vi.fn(async () => answers.shift()!());
    vi.stubGlobal("fetch", fetch);
    expect(await setupGone(new AbortController().signal, 1000, 1)).toBe(true);
    expect(fetch).toHaveBeenCalledTimes(3);
    expect(fetch.mock.calls[0]).toEqual(["/setup/api/state", expect.objectContaining({ redirect: "manual" })]);
  });
  it("is false while the wizard still answers", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response("{}", { status: 200 })));
    expect(await setupGone(new AbortController().signal, 20, 5)).toBe(false);
  });
});
