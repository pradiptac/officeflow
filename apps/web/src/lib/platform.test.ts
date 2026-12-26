import { readFileSync } from "node:fs";
import { expect, it } from "vitest";
import { actions, actor, facts, sentence, share } from "./platform";

it("knows every action of the API", () => {
  const spec = readFileSync("../../services/dms/api/openapi/platform.yaml", "utf8");
  const known = /\n {4}PlatformAction:\n[\s\S]*?enum:\n((?: {8}- .*\n)+)/.exec(spec)?.[1]?.trim().split("\n").map((line) => line.trim().slice(2));
  expect(Object.keys(actions)).toEqual(known);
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
  expect(facts({ details: { operator: "id" } })).toEqual([]);
});

it("counts the used space", () => {
  expect(share({ stored: 2 ** 29, quota_gb: 1 })).toBe(0.5);
  expect(share({ stored: 0, quota_gb: 0 })).toBe(0);
  expect(share({ stored: 1, quota_gb: 0 })).toBe(1);
  expect(share({ stored: 5, quota_gb: null })).toBe(0);
});
