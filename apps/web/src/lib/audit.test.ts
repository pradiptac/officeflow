import { readFileSync } from "node:fs";
import { expect, it } from "vitest";
import { actions, actorName, auditPath, facts, filtersOf, sentence, subject } from "./audit";

it("knows every action of the API, in the same groups", () => {
  const spec = readFileSync("../../services/dms/api/openapi/openapi.yaml", "utf8");
  const known = /\n {4}AuditAction:\n[\s\S]*?enum:\n((?: {8}- .*\n)+)/.exec(spec)?.[1]?.trim().split("\n").map((line) => line.trim().slice(2));
  expect(Object.entries(actions).flatMap(([group, { actions }]) => [group, ...Object.keys(actions)])).toEqual(known);
});

it("says who did what", () => {
  expect(actorName({ kind: "user", id: "1", name: "Asha" })).toBe("Asha");
  expect(actorName({ kind: "visitor", id: null, name: "" })).toBe("Somebody outside");
  expect(sentence({ action: "document.registered", outcome: "success" })).toBe("added a document");
  expect(sentence({ action: "user.login", outcome: "denied" })).toBe("did not let somebody in");
  expect(sentence({ action: "external_link.opened", outcome: "denied" })).toBe("could not open a link");
  expect(sentence({ action: "document.destruction_refused", outcome: "denied" })).toBe("kept a document, because it may not be destroyed");
  expect(sentence({ action: "something.new", outcome: "denied" })).toBe("was refused: something.new");
});

it("links only to what the reader can open", () => {
  const about = { document_id: "d", resource: { type: "workflow", id: "w" }, can_open: true };
  expect(subject(about, { d: "A/1, Lease" })).toEqual({ name: "A/1, Lease", href: "/documents/d" });
  expect(subject({ ...about, can_open: false }, { d: "A/1" })).toEqual({ name: "A/1", href: null });
  expect(subject({ ...about, can_open: false }, {})).toEqual({ name: "A document that is gone", href: null });
  expect(subject({ document_id: null, resource: { type: "role", id: "r" }, can_open: false }, { r: "Editor" })).toEqual({ name: "Editor", href: null });
  expect(subject({ document_id: null, resource: { type: "tenant", id: "t" }, can_open: false }, {})).toBeNull();
});

it("turns details into words", () => {
  const id = "01a2b0d7-5480-71cc-80a5-a9c4a9568f05";
  expect(facts({ user_id: id, group_id: null, grant_id: "x", manager: true }, { [id]: "Asha" })).toEqual([["Person", "Asha"], ["Manages it", "yes"]]);
  expect(facts({ title: { from: "Old", to: "New" }, tags: { added: [id], removed: [] } }, {})).toEqual([
    ["Title", "from Old to New"], ["Tags", "Added: something that is gone or that you may not see; Removed: none"],
  ]);
  expect(facts({ fields: { "Contract No": { from: null, to: 7 } }, permissions: ["audit.view"] }, {})).toEqual([["Fields", "Contract No: from nothing to 7"], ["Permissions", "audit.view"]]);
});

it("keeps the filters in the address", () => {
  expect(filtersOf({ action: "documents", actor: " ", document: " A/1 ", other: "x", from: ["a", "b"] })).toEqual({ action: "documents", document: "A/1" });
  expect(auditPath({ document: "A/1" }, "next")).toBe("/audit?document=A%2F1&cursor=next");
  expect(auditPath({ action: "" })).toBe("/audit");
});
