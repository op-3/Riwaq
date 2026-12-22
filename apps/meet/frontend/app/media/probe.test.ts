import { afterEach, expect, test, vi } from "vitest";
import { probe } from "./probe";

afterEach(() => vi.unstubAllGlobals());

// The server refuses a POST without Riwaq's header, so the upload was never measured (found in the browser test).
test("the upload carries Riwaq's header and is measured", async () => {
  vi.stubGlobal("fetch", async (_: string, init: RequestInit) => {
    if (init.method !== "POST") return new Response(new Uint8Array(1000));
    if (!new Headers(init.headers).get("X-Riwaq-Request")) return Response.json({ code: "cross_site" }, { status: 403 });
    return Response.json({ bytes: 100_000, ms: 400 });
  });
  expect((await probe("/probe")).upKbps).toBe(2000);
});

test("a refused upload is not measured, never a made-up figure", async () => {
  vi.stubGlobal("fetch", async (_: string, init: RequestInit) =>
    init.method === "POST" ? Response.json({ code: "limited" }, { status: 429 }) : new Response(new Uint8Array(1000)));
  expect((await probe("/probe")).upKbps).toBeUndefined();
});
