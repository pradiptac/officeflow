import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Upload } from "./types";
import { follow, problemOf, sendFile, type Progress } from "./upload";

const file = new File(["abc"], "a.pdf");
const target = { path: "/documents", body: { title: "A" } };
let asked: { path: string; key: string | null; body: unknown }[];
let seen: Progress[];
const report = (progress: Progress) => seen.push(progress);

function server(...answers: ([number, unknown] | "down")[]) {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    asked.push({ path: String(path), key: new Headers(options?.headers).get("Idempotency-Key"), body: options?.body && JSON.parse(String(options.body)) });
    const next = answers.shift();
    if (!next || next === "down") {
      throw new TypeError("fetch failed");
    }
    return new Response(JSON.stringify(next[1]), { status: next[0] });
  });
}

beforeEach(() => {
  asked = [];
  seen = [];
});
afterEach(() => void vi.restoreAllMocks());

it("says what the file shall become before it sends the content", async () => {
  server([201, { id: "u1" }], [202, { document: null }]);
  const put = vi.fn(async (_path: string, _file: File, sent: (part: number) => void) => (sent(0.5), { data: {} }));
  expect(await sendFile(file, "key", target, report, put)).toBe("u1");
  expect(asked).toEqual([
    { path: "/api/v1/uploads", key: "key", body: { name: "a.pdf", size: 3 } },
    { path: "/api/v1/documents", key: null, body: { title: "A", upload_id: "u1" } },
  ]);
  expect(put.mock.calls[0]?.[0]).toBe("/uploads/u1/content");
  expect(seen).toEqual([{ state: "sending", part: 0 }, { state: "sending", part: 0.5 }, { state: "checking" }]);
});

it.each([
  ["no connection", "down" as const, true],
  ["a broken gateway", [502, "<html>"] as [number, unknown], true],
  ["a full storage", [409, { error: { code: "QUOTA_EXCEEDED", message: "m" } }] as [number, unknown], true],
  ["a file that is too large", [413, { error: { code: "FILE_TOO_LARGE", message: "m" } }] as [number, unknown], false],
  ["a missing permission", [403, { error: { code: "FORBIDDEN", message: "m" } }] as [number, unknown], false],
])("stops at %s", async (_, answer, again) => {
  const put = vi.fn();
  for (const answers of [[answer], [[201, { id: "u1" }] as [number, unknown], answer]]) {
    seen = [];
    server(...answers);
    expect(await sendFile(file, "key", target, report, put)).toBeNull();
    expect(seen.at(-1)).toMatchObject({ state: "failed", again });
  }
  expect(put).not.toHaveBeenCalled();
});

const upload = (state: Upload["state"], document_id: string | null = null) => [200, { state, reason: "X", document_id }] as [number, unknown];
const now = async () => {};

it("waits through interruptions until the document exists", async () => {
  server(upload("checking"), "down", upload("stored"), upload("stored", "d1"), "down", upload("stored", "d1"), [200, { id: "d1", number: "N1" }]);
  await follow("u1", report, () => false, now);
  expect(seen).toEqual([{ state: "done", document: { id: "d1", number: "N1" } }]);
});

it("tells why a file was refused", async () => {
  server(upload("infected"));
  await follow("u1", report, () => false, now);
  expect(seen).toEqual([{ state: "failed", problem: "Refused: it contains malware (X).", again: false }]);
});

it("explains archives with a password", () => {
  expect(problemOf({ state: "failed", reason: "HAS_PASSWORD" })).toContain("without the password");
});

it("ends when nobody looks any more, or after signing out", async () => {
  server([401, {}]);
  await follow("u1", report, () => false, now);
  await follow("u1", report, () => true, now);
  expect(asked).toHaveLength(1);
  expect(seen).toEqual([]);
});

it("knows which uploads are lost", () => {
  expect((["waiting", "checking", "stored", "infected", "failed", "expired"] as const).map((state) => problemOf({ state, reason: "" }) !== null)).toEqual([false, false, false, true, true, true]);
});
