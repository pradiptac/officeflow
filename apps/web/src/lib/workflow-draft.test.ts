import { describe as group, expect, it } from "vitest";
import type { WorkflowDefinition } from "./types";
import {
  changeStep, comparisons, conditionsText, conditionText, describe, everyStep, insertStep, keysOf, missing, moveStep, newStep, placeOf, removeStep, ruleText, targets, toDefinition, toDraft, withKeys, withType, type EditingStep, type Names,
} from "./workflow-draft";

const counter = () => {
  let n = 0;
  return () => ++n;
};

const definition: WorkflowDefinition = {
  description: "Bills",
  template_id: "t1",
  archive: true,
  steps: [
    { key: "check", name: "Check", type: "review", people: [{ type: "group", id: "g1" }, { type: "field", field: "boss" }], mode: "quorum", quorum: 3, allow_author: true },
    {
      key: "size", name: "Amount", type: "choice", branches: [
        { name: "Large", if: [{ about: "field", field: "amount", is: "more_than", values: ["1000"] }, { about: "department", is: "filled" }], steps: [
          { key: "sign", name: "Sign", type: "approval", people: [{ type: "manager", up: 1 }, { type: "manager", id: "d1" }], mode: "all", due_days: 3, escalate_to: [{ type: "user", id: "u1" }], can_reject: true, send_back: "check" },
        ] },
        { name: "Otherwise", steps: [] },
      ],
    },
    { key: "both", name: "Both", type: "parallel", branches: [{ name: "A", steps: [{ key: "w", name: "Wait", type: "wait", days: 2 }] }, { name: "B", steps: [{ key: "u", name: "Until", type: "wait", until: "day" }] }] },
    { key: "end", name: "End", type: "approval", people: [{ type: "owner" }], mode: "any", allow_author: true, send_back: "author" },
  ],
};

it("keeps everything when nothing is changed", () => {
  expect(toDefinition(toDraft(definition, counter()))).toEqual(definition);
});

it("sends only what fits the type, and gives new steps their own key", () => {
  const uid = counter();
  const first: EditingStep = { ...newStep(uid), name: "Author", due_days: "", escalate_to: [{ uid: 90, type: "user", id: "x", up: 0, field: "" }] };
  const second: EditingStep = { ...newStep(uid), name: "Prüfung", type: "review", mode: "quorum", quorum: "2", send_back: first.uid };
  const third: EditingStep = { ...newStep(uid), name: "ख", send_back: second.uid, can_reject: false };
  const { steps } = toDefinition({ description: "", template: "", archive: false, steps: [first, second, third, { ...third, uid: 91 }] });
  expect(steps.map((s) => s.key)).toEqual(["author_2", "prufung", "step", "step_2"]); // "author" has a meaning of its own
  expect(steps[0]).toEqual({ key: "author_2", name: "Author", type: "approval", people: [{ type: "user", id: "" }], mode: "any", can_reject: true, send_back: "author" });
  expect(steps[1]).toEqual({ key: "prufung", name: "Prüfung", type: "review", people: [{ type: "user", id: "" }], mode: "quorum", quorum: 2 });
  expect(steps[2]!.send_back).toBe("prufung");
});

it("moves, adds and removes steps in their own row", () => {
  const { steps } = toDraft(definition, counter());
  const names = (list: EditingStep[]) => everyStep(list).map((s) => s.name).join(" ");
  const find = (name: string) => everyStep(steps).find((s) => s.name === name)!;
  expect(names(steps)).toBe("Check Amount Sign Both Wait Until End");
  expect(names(moveStep(steps, find("Both").uid, -1))).toBe("Check Both Wait Until Amount Sign End");
  expect(names(moveStep(steps, find("Check").uid, 1))).toBe("Amount Sign Check Both Wait Until End");
  expect(names(removeStep(steps, find("Amount").uid))).toBe("Check Both Wait Until End");
  expect(names(removeStep(steps, find("Wait").uid))).toBe("Check Amount Sign Both Until End");
  expect(names(changeStep(steps, find("Until").uid, { name: "New" }))).toBe("Check Amount Sign Both Wait New End");
  const more = { ...newStep(counter()), uid: 99, name: "More" };
  expect(names(insertStep(steps, null, 4, more))).toBe("Check Amount Sign Both Wait Until End More");
  expect(names(insertStep(steps, find("Both").ways[0]!.uid, 1, more))).toBe("Check Amount Sign Both Wait More Until End");
  expect(names(insertStep(steps, find("Amount").ways[1]!.uid, 0, more))).toBe("Check Amount Sign More Both Wait Until End");
});

it("sends back only to steps that surely came before", () => {
  const { steps } = toDraft(definition, counter());
  const possible = targets(steps);
  const back = Object.fromEntries(everyStep(steps).map((s) => [s.name, possible.get(s.uid)!.map((t) => t.name).join()]));
  expect(back).toEqual({ Check: "", Amount: "Check", Sign: "Check", Both: "Check", Wait: "Check", Until: "Check", End: "Check" });
});

it("makes ways once when the type is changed", () => {
  const uid = counter();
  const step = newStep(uid);
  const choice = { ...step, ...withType(step, "choice", uid) };
  expect(choice.ways.map((w) => [w.name, w.conditions.length])).toEqual([["", 1], ["Otherwise", 0]]);
  const both = { ...choice, ...withType(choice, "parallel", uid) };
  expect(both.ways).toEqual(choice.ways);
  const bare = { ...both, ways: both.ways.map((w) => ({ ...w, conditions: [] })) };
  expect(withType(bare, "choice", uid).ways?.map((w) => w.conditions.length)).toEqual([1, 0]);
  expect(withType(step, "parallel", uid).ways?.map((w) => w.conditions.length)).toEqual([0, 0]);
  expect(withType(step, "wait", uid)).toEqual({ type: "wait" });
});

it("says in words who is asked and when a way is taken", () => {
  const names: Names = { people: { u1: "Ada" }, groups: { g1: "Law" }, departments: { d1: "Sales / North" }, fields: [{ key: "amount", label: "Amount", type: "currency" }, { key: "paid", label: "Paid", type: "checkbox" }, { key: "who", label: "Who", type: "user" }] };
  expect(ruleText({ type: "user", id: "u1" }, names)).toBe("Ada");
  expect(ruleText({ type: "user", id: "u2" }, names)).toContain("no longer exists");
  expect(ruleText({ type: "user", id: "" }, names)).toContain("not chosen yet");
  expect(ruleText({ type: "group", id: "g1" }, names)).toBe("the group Law");
  expect(ruleText({ type: "manager" }, names)).toBe("the managers of the department of the document");
  expect(ruleText({ type: "manager", id: "d1", up: 2 }, names)).toBe("the managers of the department 2 levels above Sales / North");
  expect(ruleText({ type: "field", field: "who" }, names)).toBe("the person in “Who”");
  expect(conditionText({ about: "field", field: "amount", is: "more_than", values: ["5"] }, names)).toBe("“Amount” is more than 5");
  expect(conditionText({ about: "field", field: "paid", is: "none_of", values: ["true"] }, names)).toBe("“Paid” is not ticked");
  expect(conditionText({ about: "field", field: "who", is: "one_of", values: ["u1", "u2"] }, names)).toBe("“Who” is one of Ada, somebody or something that no longer exists");
  expect(conditionText({ about: "department", is: "none_of", values: ["d1"] }, names)).toBe("the department is not Sales / North");
  expect(conditionText({ about: "department", is: "empty" }, names)).toBe("the department is empty");
  expect(conditionText({ about: "classification", is: "one_of", values: ["confidential"] }, names)).toBe("the document is confidential");
  expect(conditionsText([{ about: "department", is: "filled" }, { about: "classification", is: "one_of", values: ["internal"] }], names)).toBe("The department is filled in and everyone in the department can see it");
  expect(comparisons("text").map(([is]) => is)).toEqual(["filled", "empty"]);
});

it("keeps the keys that were sent", () => {
  const uid = counter();
  const { steps } = toDraft(definition, uid);
  const more = insertStep(steps, steps[1]!.ways[1]!.uid, 0, { ...newStep(uid), name: "Sign" });
  const saved = withKeys(more);
  expect(everyStep(saved).map((s) => s.key)).toEqual(["check", "size", "sign", "sign_2", "both", "w", "u", "end"]);
  expect([...keysOf(saved)]).toEqual([...keysOf(more)]);
});

it("knows where a step stands", () => {
  const { steps } = toDraft(definition, counter());
  expect(placeOf(steps, steps[2]!.uid)).toEqual({ depth: 1, at: 2, of: 4 });
  expect(placeOf(steps, steps[1]!.ways[0]!.steps[0]!.uid)).toEqual({ depth: 2, at: 0, of: 1 });
  expect(placeOf(steps, 12345)).toBeUndefined();
});

group("what is missing", () => {
  const uid = counter();
  const good: EditingStep = { ...newStep(uid), name: "Sign", people: [{ uid: 1, type: "manager", id: "", up: 0, field: "" }] };
  const choice = { ...good, ...withType(good, "choice", uid) };
  const ways = (about: string, values: string[], is: "more_than" | "filled" = "more_than") => ({ ...choice, ways: [{ ...choice.ways[0]!, name: "Large", conditions: [{ uid: 5, about, is, values }] }, choice.ways[1]!] });
  const amount = [{ key: "amount", label: "Amount", type: "currency" as const }];
  it.each<[string, EditingStep, string | null]>([
    ["nothing", good, null],
    ["name", { ...good, name: " " }, "name"],
    ["person", { ...good, people: [...good.people, newStep(uid).people[0]!] }, "who does"],
    ["field", { ...good, people: [{ ...good.people[0]!, type: "field" }] }, "who does"],
    ["nobody", { ...good, people: [] }, "who does"],
    ["number", { ...good, mode: "quorum", quorum: "" }, "how many people"],
    ["days", { ...good, due_days: "400" }, "1 to 365"],
    ["others", { ...good, due_days: "3", escalate_to: newStep(uid).people }, "overdue"],
    ["others without days", { ...good, escalate_to: newStep(uid).people }, null],
    ["no answer", { ...good, can_reject: false, send_back: "" }, "reject it or"],
    ["review", { ...good, type: "review", can_reject: false, send_back: "" }, null],
    ["later step", { ...good, send_back: 77 }, "sent back"],
    ["wait", { ...good, type: "wait", days: "0" }, "wait"],
    ["wait for a day", { ...good, type: "wait", days: "", until: "day" }, null],
    ["way", choice, "way a name"],
    ["condition", ways("", []), "“Large”"],
    ["value", ways("field:amount", []), "“Large”"],
    ["no number", ways("field:amount", ["1e5"]), "“Large”"],
    ["filled", ways("field:amount", [], "filled"), null],
    ["all", ways("field:amount", ["1000.50"]), null],
  ])("%s", (_, step, text) => {
    const found = missing(step, [], amount);
    expect(found === null ? null : found).toEqual(text === null ? null : expect.stringContaining(text));
  });
});

it("asks the owner only together with authors", () => {
  const step = { ...newStep(counter()), name: "A" };
  const owner = { uid: 9, type: "owner" as const, id: "", up: 0, field: "" };
  const sent = (s: EditingStep) => toDefinition({ description: "", template: "", archive: false, steps: [s] }).steps[0]!.allow_author;
  expect(sent(step)).toBeUndefined();
  expect(sent({ ...step, people: [owner] })).toBe(true);
  expect(sent({ ...step, escalate_to: [owner] })).toBeUndefined();
  expect(sent({ ...step, due_days: "2", escalate_to: [owner] })).toBe(true);
});

it("describes a step", () => {
  const names: Names = { people: { u1: "Ada" }, groups: { g1: "Law" }, departments: { d1: "Sales" }, fields: [{ key: "day", label: "Due", type: "date" }, { key: "boss", label: "Boss", type: "user" }] };
  const say = (step: number, way?: number) => describe(way === undefined ? definition.steps[step]! : definition.steps[step]!.branches![way]!.steps[0]!, names, () => "Check");
  expect(say(0)).toEqual(["Asks the group Law and the person in “Boss”"]);
  expect(say(1, 0)).toEqual([
    "Asks the managers of the department one level above the department of the document and the managers of Sales",
    "3 days to answer, then one of these decides: Ada",
    "Can be sent back to “Check” or rejected",
  ]);
  expect([say(2, 0), say(2, 1), say(3)[1]]).toEqual([["2 days"], ["Until the day in “Due”"], "Can be sent back to the author"]);
});
