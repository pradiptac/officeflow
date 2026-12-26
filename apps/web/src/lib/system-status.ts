import "server-only";
import { origin } from "./api";

export type SystemStatus = "ok" | "degraded" | "unavailable" | "unreachable";

const known: readonly string[] = ["ok", "degraded", "unavailable"] satisfies SystemStatus[];

/** Asks the DMS API for its state. Never throws: a failing API is a state of its own. */
export async function getSystemStatus(): Promise<SystemStatus> {
  const base = process.env.DMS_API_URL;
  if (!base) {
    throw new Error("DMS_API_URL is not set");
  }
  try {
    const response = await fetch(new URL("/api/v1/system/status", base), {
      cache: "no-store",
      headers: await origin(),
      signal: AbortSignal.timeout(3000),
    });
    const body: unknown = response.ok ? await response.json() : null;
    if (typeof body === "object" && body !== null && "status" in body) {
      const { status } = body;
      if (typeof status === "string" && known.includes(status)) {
        return status as SystemStatus;
      }
    }
    console.error(JSON.stringify({ msg: "unexpected answer from the API", status: response.status }));
  } catch (error) {
    console.error(JSON.stringify({ msg: "API is not reachable", error: String(error) }));
  }
  return "unreachable";
}
