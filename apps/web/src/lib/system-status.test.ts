import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { getSystemStatus } from "./system-status";

vi.mock("server-only", () => ({}));
vi.mock("next/headers", () => ({ headers: () => Promise.resolve(new Headers({ "x-forwarded-for": "203.0.113.7" })) }));

function answer(body: unknown, status = 200) {
  return vi.spyOn(globalThis, "fetch").mockResolvedValue(Response.json(body, { status }));
}

describe("getSystemStatus", () => {
  beforeEach(() => {
    vi.stubEnv("DMS_API_URL", "http://api:8080");
    vi.spyOn(console, "error").mockImplementation(() => {});
  });
  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllEnvs();
  });

  it.each(["ok", "degraded", "unavailable"])("passes on %s", async (status) => {
    const fetch = answer({ status });
    expect(await getSystemStatus()).toBe(status);
    expect(fetch.mock.calls[0]?.[1]?.headers).toEqual({ "X-Forwarded-For": "203.0.113.7" });
    expect(String(fetch.mock.calls[0]?.[0])).toBe("http://api:8080/api/v1/system/status");
  });

  it.each([
    ["an unknown state", { status: "great" }, 200],
    ["a body without a state", {}, 200],
    ["an empty body", null, 200],
    ["an error", { status: "ok" }, 502],
  ])("treats %s as unreachable", async (_, body, status) => {
    answer(body, status);
    expect(await getSystemStatus()).toBe("unreachable");
  });

  it("treats a network failure as unreachable", async () => {
    vi.spyOn(globalThis, "fetch").mockRejectedValue(new TypeError("fetch failed"));
    expect(await getSystemStatus()).toBe("unreachable");
  });

  it("refuses to run without configuration", async () => {
    vi.stubEnv("DMS_API_URL", "");
    await expect(getSystemStatus()).rejects.toThrow("DMS_API_URL");
  });
});
