import "server-only";
import { request } from "node:http";
import { request as secureRequest } from "node:https";

export type Me = {
  user: { id: string; email: string; name: string };
  tenant: { slug: string; name: string };
};

export type Session =
  | { state: "signed-in"; me: Me }
  | { state: "signed-out" }
  | { state: "no-tenant" } // nobody has this address
  | { state: "failed" };

/**
 * Asks the DMS API who is logged in. The API decides by host name and cookie, so both
 * are passed on. fetch() cannot be used: it does not allow a different host name.
 */
export async function getSession(host: string, cookie: string): Promise<Session> {
  const base = process.env.DMS_API_URL;
  if (!base) {
    throw new Error("DMS_API_URL is not set");
  }
  try {
    const { status, body } = await get(new URL("/api/v1/me", base), { host, cookie });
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

function get(url: URL, headers: Record<string, string>): Promise<{ status: number; body: string }> {
  return new Promise((resolve, reject) => {
    const send = url.protocol === "https:" ? secureRequest : request;
    // Longer than the 5 seconds the API waits for Keycloak.
    send(url, { headers, signal: AbortSignal.timeout(8000) }, (response) => {
      let body = "";
      response.setEncoding("utf8");
      response.on("data", (part: string) => (body += part));
      response.on("end", () => resolve({ status: response.statusCode ?? 0, body }));
      response.on("error", reject);
    })
      .on("error", reject)
      .end();
  });
}

function isMe(value: unknown): value is Me {
  const me = value as Partial<Me> | null;
  return typeof me?.user?.email === "string" && typeof me.user.name === "string" && typeof me.tenant?.name === "string";
}
