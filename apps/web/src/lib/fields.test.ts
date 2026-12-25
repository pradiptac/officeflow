import { expect, it } from "vitest";
import { carry, defaults, shown, toInputs, toValues } from "./fields";
import type { Field } from "./types";

const field = (key: string, type: Field["type"], more: Partial<Field> = {}): Field => ({ key, label: key, type, ...more });
const keys = (fields: Field[]) => fields.map((f) => f.key).join(" ");

it("turns values into inputs and back", () => {
  const fields = [field("n", "number"), field("d", "decimal"), field("m", "multi_select"), field("c", "checkbox"), field("t", "text"), field("o", "checkbox")];
  const values = { n: 5, d: "2.50", m: ["A"], c: true, t: null, o: false };
  expect(toInputs(values)).toEqual({ n: "5", d: "2.50", m: ["A"], c: true, t: "", o: false });
  expect(toValues(fields, toInputs(values))).toEqual(values);
  expect(toValues(fields, {})).toEqual({ n: null, d: null, m: null, c: false, t: null, o: false });
});

// The same cases as TestConditionsAndDefaults of the API.
const rent = [
  field("kind", "select", { options: ["Purchase", "Rent"], default: "Rent" }),
  field("extras", "multi_select", { show_if: { field: "kind", is: ["Rent"] } }),
  field("place", "text", { show_if: { field: "extras", is: ["Parking"] } }),
  field("signed", "checkbox"),
  field("why", "text", { show_if: { field: "signed", is: ["false"] } }),
];

it.each([
  [{}, "kind signed why"],
  [{ kind: "Rent" }, "kind extras signed why"],
  [{ kind: "Rent", extras: ["Garden", "Parking"], signed: true }, "kind extras place signed"],
  [{ kind: "Purchase", extras: ["Parking"], place: "P1", signed: true }, "kind signed"],
])("shows the fields for %j", (inputs, want) => {
  expect(keys(shown(rent, inputs))).toBe(want);
  expect(Object.keys(toValues(rent, inputs)).join(" ")).toBe(want);
});

it("keeps what still fits in another version", () => {
  expect(defaults(rent)).toEqual({ kind: "Rent" });
  const next = [field("kind", "text"), field("place", "text", { default: "P0" }), field("new", "number", { default: 0 })];
  expect(carry(rent, next, { kind: "Rent", place: "P1", signed: true })).toEqual({ place: "P1", new: "0" });
});
