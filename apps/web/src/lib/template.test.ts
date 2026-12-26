import { expect, it } from "vitest";
import { newField, toDefinition, toDraft, type Draft, type Editing } from "./template";
import type { Definition } from "./types";

const definition: Definition = {
  description: "Bills",
  classification: "confidential",
  tags: ["t1"],
  workflow: "w1",
  retention: "r1",
  fields: [
    { key: "kind", label: "Kind", type: "select", help: "", required: true, options: ["A", "B"], default: "A" },
    { key: "amount", label: "Amount", type: "currency", help: "Net", required: false, currency: "EUR", decimals: 0, min: "0", max: "", show_if: { field: "kind", is: ["B"] } },
    { key: "pages", label: "Pages", type: "number", help: "", required: false, min: "1", max: "9", default: 0 },
    { key: "code", label: "Code", type: "text", help: "", required: false, max_length: 5, pattern: "[A-Z]+" },
  ],
};
const draft = (...fields: Partial<Editing>[]): Draft => ({ description: "", classification: "internal", tags: [], workflow: "", retention: "", fields: fields.map((f, i) => ({ ...newField(i + 1), ...f })) });

it("keeps everything when nothing is changed", () => {
  expect(toDefinition(toDraft(definition, [{ id: "t1", name: "Bill" }]), {})).toEqual(definition);
});

it("gives new fields a key that was never used", () => {
  const got = toDefinition(draft({ label: "Größe (m²)" }, { label: "Amount" }, { label: "amount" }, { label: "राशि" }, { label: "2nd name" }, { key: "size", label: "New name" }, { label: "Size" }, { label: "x".repeat(99) }), { amount: "text" });
  expect(got.fields.map((f) => f.key)).toEqual(["gro_e_m2", "amount_2", "amount_3", "field", "nd_name", "size", "size_2", "x".repeat(35)]);
});

it("sends only what fits the type, and conditions with the key", () => {
  const got = toDefinition(draft({ label: "Paid", type: "checkbox", options: "x", min: "3", default: false }, { label: "When", type: "date", pattern: "x", min: "2026-01-01", show_if: { uid: 1, is: ["true"] } }, { label: "Who", type: "user", default: "x" }, { label: "Way", type: "select", options: " Cash \n\nCard" }), {});
  expect(got.fields).toEqual([
    { key: "paid", label: "Paid", type: "checkbox", help: "", required: false },
    { key: "when", label: "When", type: "date", help: "", required: false, min: "2026-01-01", max: "", show_if: { field: "paid", is: ["true"] } },
    { key: "who", label: "Who", type: "user", help: "", required: false },
    { key: "way", label: "Way", type: "select", help: "", required: false, options: ["Cash", "Card"] },
  ]);
});
