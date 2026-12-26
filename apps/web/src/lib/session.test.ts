import { createServer, type IncomingHttpHeaders, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { getSession } from "./session";

vi.mock("server-only", () => ({}));
vi.mock("next/headers", () => ({ headers: () => Promise.resolve(new Headers({ "x-forwarded-for": "203.0.113.7" })) }));

const me = { user: { id: "1", email: "ada@acme.example", name: "Ada" }, tenant: { slug: "acme", name: "Acme" }, permissions: [] };
let server: Server;
let received: IncomingHttpHeaders;
let answer: { status: number; body: string };

beforeEach(async () => {
  server = createServer((request, response) => {
    received = request.headers;
    response.writeHead(answer.status).end(answer.body);
  });
  await new Promise<void>((done) => server.listen(0, "127.0.0.1", done));
  vi.stubEnv("DMS_API_URL", `http://127.0.0.1:${(server.address() as AddressInfo).port}`);
  vi.spyOn(console, "error").mockImplementation(() => {});
});
afterEach(() => {
  server.close();
  vi.restoreAllMocks();
  vi.unstubAllEnvs();
});

it("passes on host name and cookie, so the API can choose the tenant, and the address, so it can count", async () => {
  answer = { status: 200, body: JSON.stringify(me) };
  expect(await getSession("acme.dms.example", "a=b")).toEqual({ state: "signed-in", me });
  expect(received).toMatchObject({ host: "acme.dms.example", cookie: "a=b", "x-forwarded-for": "203.0.113.7" });
});

it.each([
  [401, '{"error":{"code":"NOT_LOGGED_IN"}}', "signed-out"],
  [404, '{"error":{"code":"TENANT_NOT_FOUND"}}', "no-tenant"],
  [404, '{"error":{"code":"NOT_FOUND"}}', "failed"],
  [503, '{"error":{"code":"IDENTITY_UNAVAILABLE"}}', "failed"],
  [200, "{}", "failed"],
  [200, "null", "failed"],
  [502, "<html>", "failed"],
])("turns %i %s into %s", async (status, body, state) => {
  answer = { status, body };
  expect(await getSession("acme.dms.example", "")).toEqual({ state });
});

it("survives an API that is not there", async () => {
  vi.stubEnv("DMS_API_URL", "http://127.0.0.1:1");
  expect(await getSession("acme.dms.example", "")).toEqual({ state: "failed" });
});
