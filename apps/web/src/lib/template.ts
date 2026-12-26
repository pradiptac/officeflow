import { lines } from "./form";
import { defaults, toValue, type Inputs } from "./fields";
import type { Definition, Field, FieldType, Named } from "./types";

/**
 * A field while a template is changed. Conditions point to the uid, because a new field has
 * no key yet. Settings that do not fit the type stay until saving, so that trying another
 * type loses nothing.
 */
export type Editing = {
  uid: number;
  key?: string; // kept when the label changes
  label: string;
  type: FieldType;
  help: string;
  required: boolean;
  options: string; // one per line
  max_length: string;
  pattern: string;
  min: string;
  max: string;
  decimals: string;
  currency: string;
  default: Inputs[string];
  show_if: { uid: number; is: string[] } | null;
};

export type Draft = { description: string; classification: Definition["classification"]; tags: Named[]; workflow: string; retention: string; fields: Editing[] };

export const newField = (uid: number): Editing => ({
  uid, label: "", type: "text", help: "", required: false, options: "", max_length: "", pattern: "", min: "", max: "", decimals: "2", currency: "", default: "", show_if: null,
});

export function toDraft({ description, classification, workflow, retention, fields }: Definition, tags: Named[]): Draft {
  const uid = new Map(fields.map((f, i) => [f.key, i + 1]));
  return {
    description,
    classification,
    tags,
    workflow: workflow ?? "",
    retention: retention ?? "",
    fields: fields.map((f) => ({
      ...newField(uid.get(f.key)!),
      key: f.key,
      label: f.label,
      type: f.type,
      help: f.help ?? "",
      required: f.required ?? false,
      options: (f.options ?? []).join("\n"),
      max_length: f.max_length ? String(f.max_length) : "",
      pattern: f.pattern ?? "",
      min: f.min ?? "",
      max: f.max ?? "",
      decimals: String(f.decimals ?? (f.type === "decimal" || f.type === "currency" ? 0 : 2)),
      currency: f.currency ?? "",
      default: defaults([f])[f.key] ?? "",
      show_if: f.show_if ? { uid: uid.get(f.show_if.field)!, is: f.show_if.is } : null,
    })),
  };
}

/** taken are the keys of all published versions: a new field must not get the key of an old one. */
export function toDefinition({ description, classification, tags, workflow, retention, fields }: Draft, taken: Record<string, FieldType>): Definition {
  const used = new Set([...Object.keys(taken), ...fields.flatMap((f) => f.key ?? [])]);
  const keys = new Map(fields.map((f) => [f.uid, f.key ?? newKey(f.label, used)]));
  return {
    description,
    classification,
    tags: tags.map((t) => t.id),
    workflow: workflow || null,
    retention: retention || null,
    fields: fields.map((f) => toField(f, keys)),
  };
}

const settings = (f: Editing): Partial<Field> => {
  const limits = { min: f.min, max: f.max };
  switch (f.type) {
    case "text":
      return { max_length: Number(f.max_length), pattern: f.pattern.trim() };
    case "textarea":
      return { max_length: Number(f.max_length) };
    case "number":
    case "date":
      return limits;
    case "decimal":
      return { ...limits, decimals: Number(f.decimals) };
    case "currency":
      return { ...limits, decimals: Number(f.decimals), currency: f.currency.trim().toUpperCase() };
    case "select":
    case "multi_select":
      return { options: lines(f.options) };
  }
  return {};
};

export const hasDefault = (type: FieldType) => !["user", "department", "group", "document"].includes(type);

function toField(f: Editing, keys: Map<number, string>): Field {
  const field: Field = { key: keys.get(f.uid)!, label: f.label, type: f.type, help: f.help, required: f.required, ...settings(f) };
  const value = hasDefault(f.type) ? toValue(f, f.default) : null;
  if (value !== null && value !== false) {
    field.default = value;
  }
  if (f.show_if) {
    field.show_if = { field: keys.get(f.show_if.uid) ?? "", is: f.show_if.is };
  }
  return field;
}

/** A readable key that is not used yet. */
export function newKey(label: string, used: Set<string>, empty = "field"): string {
  const word = label.normalize("NFKD").replace(/\p{M}/gu, "").toLowerCase().replace(/[^a-z0-9]+/g, "_").replace(/^[^a-z]+|_+$/g, "").slice(0, 35).replace(/_+$/, "") || empty;
  let key = word;
  for (let n = 2; used.has(key); n++) {
    key = `${word}_${n}`;
  }
  used.add(key);
  return key;
}
