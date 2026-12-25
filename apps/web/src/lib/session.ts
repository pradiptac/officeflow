import "server-only";
import { headers } from "next/headers";
import { cache } from "react";
import { get } from "./api";
import type { Me } from "./types";

export type Session =
  | { state: "signed-in"; me: Me }
  | { state: "signed-out" }
  | { state: "no-tenant" } // nobody has this address
  | { state: "failed" };

/** The session of the current request, asked only once per page. */
export const currentSession = cache(async () => {
  const requested = await headers();
  return getSession(requested.get("host") ?? "", requested.get("cookie") ?? "");
});

/** Asks the DMS API who is logged in. Never throws because of the API. */
export async function getSession(host: string, cookie: string): Promise<Session> {
  try {
    const { status, body } = await get("/api/v1/me", host, cookie);
    if (status === 401) {
      return { state: "signed-out" };
    }
    const answer: unknown = JSON.parse(body);
    if (status === 200 && isMe(answer)) {
      return { state: "signed-in", me: answer };
    }
    if (status === 404 && body.includes('"TENANT_NOT_FOUND"')) {
      return { state: "no-tenant" };
    }
    console.error(JSON.stringify({ msg: "unexpected answer from the API", status }));
  } catch (error) {
    console.error(JSON.stringify({ msg: "API is not reachable", error: String(error) }));
  }
  return { state: "failed" };
}

function isMe(value: unknown): value is Me {
  const me = value as Partial<Me> | null;
  return typeof me?.user?.email === "string" && typeof me.user.name === "string" && typeof me.tenant?.name === "string" && Array.isArray(me.permissions);
}
