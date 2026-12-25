import type { Field, FieldType, Value, Values } from "./types";

/** What people call the types of fields, in the order of a selection. */
export const typeNames: Record<FieldType, string> = {
  text: "Text",
  textarea: "Long text",
  number: "Whole number",
  decimal: "Decimal number",
  currency: "Amount of money",
  date: "Date",
  datetime: "Date and time",
  select: "One choice",
  multi_select: "Several choices",
  checkbox: "Yes or no",
  user: "Person",
  department: "Department",
  group: "Group",
  document: "Another document",
};

/** What stands in the inputs of a form: numbers are still text. */
export type Inputs = Record<string, string | string[] | boolean>;

const asInput = (value: Value | undefined): Inputs[string] => (typeof value === "number" ? String(value) : (value ?? ""));

/** The inputs for saved values. */
export const toInputs = (values: Values): Inputs => Object.fromEntries(Object.entries(values).map(([key, value]) => [key, asInput(value)]));

/** The inputs for a new document. */
export const defaults = (fields: Field[]): Inputs => Object.fromEntries(fields.filter((f) => f.default !== undefined).map((f) => [f.key, asInput(f.default)]));

/** Takes over what still fits when the fields change, and uses the defaults for the rest. */
export function carry(from: Field[], to: Field[], inputs: Inputs): Inputs {
  const kept = to.filter((f) => inputs[f.key] !== undefined && from.some((old) => old.key === f.key && old.type === f.type));
  return { ...defaults(to), ...Object.fromEntries(kept.map((f) => [f.key, inputs[f.key]!])) };
}

/** The fields that are shown with these inputs. The API decides in the same way. */
export function shown(fields: Field[], inputs: Inputs): Field[] {
  const seen: Inputs = {};
  return fields.filter((f) => {
    if (f.show_if && !matches(seen[f.show_if.field], f.show_if.is)) {
      return false; // also if the other field is not shown itself
    }
    seen[f.key] = f.type === "checkbox" ? inputs[f.key] === true : (inputs[f.key] ?? "");
    return true;
  });
}

const matches = (input: Inputs[string] | undefined, is: string[]) => (Array.isArray(input) ? input : [String(input ?? "")]).some((v) => is.includes(v));

/** What is sent to the API. */
export function toValues(fields: Field[], inputs: Inputs): Values {
  return Object.fromEntries(shown(fields, inputs).map((f) => [f.key, toValue(f, inputs[f.key])]));
}

export function toValue({ type }: Pick<Field, "type">, input: Inputs[string] | undefined): Value {
  if (type === "checkbox") {
    return input === true;
  }
  if (input === undefined || input === "" || input === false) {
    return null;
  }
  return type === "number" ? Number(input) : input;
}
