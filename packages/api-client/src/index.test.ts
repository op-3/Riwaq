import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError, createClient } from "./index";

const answer = (status: number, body: string | null, type = "application/json") =>
  vi.stubGlobal("fetch", vi.fn(async () => new Response(body, { status, headers: body ? { "Content-Type": type } : {} })));

describe("createClient", () => {
  afterEach(() => vi.unstubAllGlobals());
  const api = createClient("/api", () => {});

  it("reads a JSON answer", async () => {
    answer(200, '{"phase":"collecting"}');
    expect(await api.get("/state")).toEqual({ phase: "collecting" });
  });
  it("accepts success without a body: 204, and 202 when work has only started", async () => {
    for (const status of [202, 204]) {
      answer(status, null);
      await expect(api.post("/install")).resolves.toBeUndefined();
    }
  });
  it("turns a problem into an ApiError, and a 401 signs out", async () => {
    const out = vi.fn();
    answer(401, '{"title":"Sign in","status":401,"code":"setup_session"}', "application/problem+json");
    const err = await createClient("/api", out).get("/state").catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).code).toBe("setup_session");
    expect(out).toHaveBeenCalledOnce();
  });
});
