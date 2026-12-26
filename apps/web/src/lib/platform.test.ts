import { readFileSync } from "node:fs";
import { expect, it } from "vitest";
import { actions, actor, afterwards, allows, day, facts, lastMonths, monthName, notice, noticeKinds, programs, sentence, setupSteps, share, trouble, troubles, unreachable, working, type Setup } from "./platform";

it("knows every action of the API", () => {
  const spec = readFileSync("../../services/dms/api/openapi/platform.yaml", "utf8");
  const known = (name: string) => new RegExp(`\\n {4}${name}:\\n[\\s\\S]*?enum:\\n((?: {8}- .*\\n)+)`).exec(spec)?.[1]?.trim().split("\n").map((line) => line.trim().slice(2));
  expect(Object.keys(actions)).toEqual(known("PlatformAction"));
  expect(Object.keys(troubles)).toEqual(known("ProblemKind"));
  expect(spec).toContain(`NoticeKind: { type: string, enum: [${Object.keys(noticeKinds).join(", ")}] }`);
  expect(spec).toContain(`enum: [${["api", "worker", "provisioner", "platform"].join(", ")}]`);
  expect(Object.keys(programs)).toHaveLength(4);
});

it("says who did what", () => {
  expect(actor({ actor_kind: "operator", actor_name: "Olga" })).toBe("Olga");
  expect(actor({ actor_kind: "command", actor_name: "" })).toBe("Somebody at the command line");
  expect(sentence({ action: "tenant.suspended", outcome: "success" })).toBe("suspended an organization");
  expect(sentence({ action: "operator.login", outcome: "denied" })).toContain("refused");
});

it("turns details into words", () => {
  expect(facts({ details: { reason: "Not paid" } })).toEqual(["Reason: Not paid"]);
  expect(facts({ details: { quota_gb: 2000, old_quota_gb: 10, max_file_mb: 5, old_max_file_mb: 5 } })).toEqual(["Storage: 10 GB → 2,000 GB"]);
  expect(facts({ details: { most_people: 5, old_most_people: null } })).toEqual(["People: no limit → 5"]);
  expect(facts({ details: { most_people: null, old_most_people: 5, quota_gb: 1, old_quota_gb: null } })).toEqual(["Storage: 1 GB", "People: 5 → no limit"]);
  expect(facts({ details: { most_people: null, old_most_people: null } })).toEqual([]);
  expect(facts({ details: { plan: "", old_plan: "Small" } })).toEqual(["Plan: Small → none"]);
  expect(facts({ details: { plan: "Small", old_plan: "Small", own_limits: true, ends_on: "2027-03-31", reference: "C-1" } })).toEqual(["With limits of its own", "Until 31 Mar 2027", "Customer number: C-1"]);
  expect(facts({ details: { plan: "Large", offered: false, month: "2026-12" } })).toEqual(["Plan: Large", "Not offered any more", "Month: December 2026"]);
  expect(facts({ details: { operator: "id" } })).toEqual([]);
  expect(facts({ details: { name: { from: "Acme", to: "Acme Group" } } })).toEqual(["Name: Acme → Acme Group"]);
});

it("counts the used space", () => {
  expect(share({ stored: 2 ** 29, quota_gb: 1 })).toBe(0.5);
  expect(share({ stored: 0, quota_gb: 0 })).toBe(0);
  expect(share({ stored: 1, quota_gb: 0 })).toBe(1);
  expect(share({ stored: 5, quota_gb: null })).toBe(0);
});

const setup = (change: Partial<Setup>): Setup => ({ todo: [], stopped: false, problem: "", attempts: 0, next_try_at: "", admin_email: "", ...change });

it("shows how far setting up is", () => {
  const states = (change: Partial<Setup>) => setupSteps({ status: "provisioning", setup: setup(change) })?.map((s) => s.state).join(" ");
  expect(states({ todo: ["login", "storage", "administrator"] })).toBe("active ahead ahead ahead");
  expect(states({ todo: ["administrator"] })).toBe("done done active ahead");
  expect(states({ todo: ["storage", "administrator"], stopped: true })).toBe("done stopped ahead ahead");
  expect(setupSteps({ status: "active", setup: setup({ todo: ["invitation"] }) })).toBeNull();
  expect(setupSteps({ status: "provisioning", setup: null })).toBeNull();
});

it("knows what goes on afterwards", () => {
  expect(afterwards({ status: "active", setup: setup({ todo: ["invitation"] }) })).toContain("invitation");
  expect(afterwards({ status: "active", setup: setup({ todo: ["login"] }) })).toContain("name");
  expect(afterwards({ status: "active", setup: setup({}) })).toBeNull();
  expect(afterwards({ status: "provisioning", setup: setup({ todo: ["login"] }) })).toBeNull();
  expect([working({ setup: setup({ todo: ["login"] }) }), working({ setup: setup({ todo: ["login"], stopped: true }) }), working({ setup: setup({}) }), working({ setup: null })]).toEqual([true, false, false, false]);
});

it("names problems without technical words", () => {
  expect(trouble({ kind: "text_failed", count: 1 })).toBe("The text of 1 file could not be read");
  expect(trouble({ kind: "text_failed", count: 1200 })).toBe("The text of 1,200 files could not be read");
  expect(trouble({ kind: "new", count: 1 })).toBe("new");
  expect(unreachable({ services: { postgres: true, solr: false, clamav: false } })).toBe("Cannot reach: search, virus scanner");
  expect(unreachable({ services: { postgres: true } })).toBe("");
});

it("names days, months and limits", () => {
  expect(day("2026-12-26")).toBe("26 Dec 2026");
  expect(monthName("2024-02")).toBe("February 2024");
  expect(lastMonths(3, new Date("2026-01-31T23:59:59Z"))).toEqual(["2026-01", "2025-12", "2025-11"]);
  expect(allows({ quota_gb: 2000, max_file_mb: 1024, most_people: null })).toBe("2,000 GB, files up to 1,024 MB, any number of people");
  expect(allows({ quota_gb: 1, max_file_mb: 5, most_people: 1 })).toBe("1 GB, files up to 5 MB, 1 person");
  expect(notice({ kind: "subscription_ending", ends_on: "2027-01-05" })).toBe("The subscription ends soon: 5 Jan 2027");
});
