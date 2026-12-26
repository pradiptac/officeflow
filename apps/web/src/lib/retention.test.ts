import { expect, it } from "vitest";
import { dateFields, describePeriod, documentCount, rulesFor, withoutEnd } from "./retention";
import type { Period, RetentionRule, Template } from "./types";

const rule = (period: Partial<Period>, more: Partial<RetentionRule> = {}): RetentionRule => ({
  id: "r", name: "R", description: "", active: true, revision: 1, template: null, field_label: null, ...more,
  period: { starts: "registered", template_id: null, field: null, counts_from: "day", amount: 10, unit: "year", ...period },
});

it("says how long a rule keeps documents", () => {
  const contract = { template: { id: "t", name: "Contract" }, field_label: "End" };
  expect(describePeriod(rule({}))).toBe("10 years from the day when it is added");
  expect(describePeriod(rule({ amount: 1, unit: "month", counts_from: "year", starts: "archived" }))).toBe("1 month from the end of the year in which it is archived");
  expect(describePeriod(rule({ amount: 90, unit: "day", counts_from: "financial_year" }))).toBe("90 days from the end of the financial year in which it is added");
  expect(describePeriod(rule({ starts: "field" }, contract))).toBe("10 years from “End” (Contract)");
  expect(describePeriod(rule({ starts: "field", counts_from: "year" }, contract))).toBe("10 years from the end of the year of “End” (Contract)");
  expect(describePeriod(rule({ starts: "field" }, { ...contract, field_label: null }))).toBe("10 years from a field that no longer exists (Contract)");
  expect(describePeriod(rule({ amount: null, unit: null }))).toBe("Forever");
});

it("says why there is no date yet", () => {
  const keeping = { id: "r", name: "R", begins_on: null, ends_on: null, over: false };
  expect(withoutEnd({ ...keeping, starts: "registered", forever: true })).toBe("Forever");
  expect(withoutEnd({ ...keeping, starts: "archived", forever: false })).toBe("Counts from when it is archived");
  expect(withoutEnd({ ...keeping, starts: "field", forever: false })).toBe("The date that it counts from is missing");
});

it("offers only fields and rules that fit", () => {
  const template = (id: string, ...types: ("date" | "text")[]) => ({ id, name: id, definition: { fields: types.map((type, i) => ({ key: `f${i}`, label: `F${i}`, type })) } }) as unknown as Template;
  expect(dateFields([template("a", "text", "date"), template("b", "text"), { ...template("c"), definition: null }])).toEqual([{ id: "a", name: "a", fields: [{ key: "f1", label: "F1" }] }]);
  const rules = [rule({}, { id: "all" }), rule({}, { id: "off", active: false }), rule({ starts: "field", template_id: "a" }, { id: "a" }), rule({ starts: "field", template_id: "b" }, { id: "b" })];
  expect(rulesFor(rules).map((r) => r.id)).toEqual(["all"]);
  expect(rulesFor(rules, "a").map((r) => r.id)).toEqual(["all", "a"]);
  expect([documentCount(1), documentCount(0)]).toEqual(["1 document", "0 documents"]);
});
