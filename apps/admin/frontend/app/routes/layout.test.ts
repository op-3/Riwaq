import { beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "@riwaq/api-client";

const get = vi.fn();
vi.mock("../lib/api", () => ({ api: { get: (...a: unknown[]) => get(...a) } }));
// The real rule, without the page parts around it (modules are loaded afresh for each test).
vi.mock("../components/monitoring-parts", () => ({
  passing: (e: unknown) => e instanceof TypeError || [502, 503, 504].includes((e as { status?: number }).status ?? 0),
}));

const problem = (status: number) => new ApiError({ title: "", status, code: "x" });

describe("the layout's person", () => {
  beforeEach(() => { vi.resetModules(); get.mockReset(); });
  it("is kept while Admin restarts, and read again once it answers", async () => {
    const { clientLoader } = await import("./layout");
    get.mockResolvedValueOnce({ id: "a", v: 1 });
    expect(await clientLoader()).toEqual({ id: "a", v: 1 });
    get.mockRejectedValueOnce(problem(503));
    expect(await clientLoader()).toEqual({ id: "a", v: 1 });
    get.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    expect(await clientLoader()).toEqual({ id: "a", v: 1 });
    get.mockResolvedValueOnce({ id: "a", v: 2 });
    expect(await clientLoader()).toEqual({ id: "a", v: 2 });
  });
  it("is not kept when the session ended, nor invented when there was none", async () => {
    const { clientLoader } = await import("./layout");
    get.mockRejectedValueOnce(problem(503));
    await expect(clientLoader()).rejects.toMatchObject({ status: 503 });
    get.mockResolvedValueOnce({ id: "a" });
    await clientLoader();
    get.mockRejectedValueOnce(problem(401));
    await expect(clientLoader()).rejects.toMatchObject({ status: 401 });
  });
});
