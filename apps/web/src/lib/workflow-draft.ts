import { newKey } from "./template";
import { list } from "./workflow";
import type { Condition, Field, Rule, Step, WorkflowDefinition } from "./types";

/**
 * A workflow while it is changed. Everything has a uid, because new steps have no key yet.
 * Settings that do not fit the type stay until saving, so that trying another type loses
 * nothing.
 */
export type EditingStep = {
  uid: number;
  key?: string; // kept when the name changes
  name: string;
  type: Step["type"];
  people: EditingRule[];
  mode: NonNullable<Step["mode"]>;
  quorum: string;
  allow_author: boolean;
  due_days: string;
  escalate_to: EditingRule[];
  can_reject: boolean;
  send_back: "" | "author" | number; // the uid of an earlier step
  ways: EditingWay[];
  days: string;
  until: string; // empty: wait a number of days
};

export type EditingRule = { uid: number; type: Rule["type"]; id: string; up: number; field: string };

/** about is "department", "classification" or "field:" and a key. */
export type EditingCondition = { uid: number; about: string; is: Condition["is"]; values: string[] };

export type EditingWay = { uid: number; name: string; conditions: EditingCondition[]; steps: EditingStep[] };

export type WorkflowDraft = { description: string; template: string; archive: boolean; steps: EditingStep[] };

export type Uid = () => number;

export const newRule = (uid: Uid): EditingRule => ({ uid: uid(), type: "user", id: "", up: 0, field: "" });
export const newCondition = (uid: Uid): EditingCondition => ({ uid: uid(), about: "", is: "one_of", values: [] });
export const newWay = (uid: Uid, type: Step["type"]): EditingWay => ({ uid: uid(), name: "", conditions: type === "choice" ? [newCondition(uid)] : [], steps: [] });
export const newStep = (uid: Uid): EditingStep => ({
  uid: uid(), name: "", type: "approval", people: [newRule(uid)], mode: "any", quorum: "2", allow_author: false, due_days: "", escalate_to: [], can_reject: true, send_back: "author", ways: [], days: "7", until: "",
});

/** What a step needs when it gets another type. The last way of a choice is for all other documents. */
export function withType(step: EditingStep, type: Step["type"], uid: Uid): Partial<EditingStep> {
  if (!hasWays({ type })) {
    return { type };
  }
  if (step.ways.length > 0) {
    const last = step.ways.length - 1;
    return { type, ways: step.ways.map((w, i) => (type === "choice" && i < last && w.conditions.length === 0 ? { ...w, conditions: [newCondition(uid)] } : w)) };
  }
  return { type, ways: type === "choice" ? [newWay(uid, type), { ...newWay(uid, "parallel"), name: "Otherwise" }] : [newWay(uid, type), newWay(uid, type)] };
}

export function toDraft({ description, template_id, archive, steps }: WorkflowDefinition, uid: Uid): WorkflowDraft {
  const uids = new Map<string, number>(); // a step only points to those before it
  const rules = (list: Rule[] = []) => list.map((r): EditingRule => ({ uid: uid(), type: r.type, id: r.id ?? "", up: r.up ?? 0, field: r.field ?? "" }));
  const row = (list: Step[]): EditingStep[] =>
    list.map((s) => {
      const step = newStep(uid);
      uids.set(s.key, step.uid);
      return {
        ...step,
        key: s.key,
        name: s.name,
        type: s.type,
        people: rules(s.people),
        mode: s.mode ?? "any",
        quorum: s.quorum ? String(s.quorum) : step.quorum,
        allow_author: s.allow_author ?? false,
        due_days: s.due_days ? String(s.due_days) : "",
        escalate_to: rules(s.escalate_to),
        can_reject: s.can_reject ?? false,
        send_back: !s.send_back || s.send_back === "author" ? (s.send_back as "" | "author" | undefined) || "" : (uids.get(s.send_back) ?? ""),
        ways: (s.branches ?? []).map((b) => ({
          uid: uid(),
          name: b.name,
          conditions: (b.if ?? []).map((c) => ({ uid: uid(), about: c.about === "field" ? `field:${c.field}` : c.about, is: c.is, values: c.values ?? [] })),
          steps: row(b.steps),
        })),
        days: s.days ? String(s.days) : step.days,
        until: s.until ?? "",
      };
    });
  return { description, template: template_id ?? "", archive: archive ?? false, steps: row(steps) };
}

/** The keys of all steps. New ones get theirs from the name; "author" has a meaning of its own. */
export function keysOf(steps: EditingStep[]): Map<number, string> {
  const all = everyStep(steps);
  const used = new Set(["author", ...all.flatMap((s) => s.key ?? [])]);
  return new Map(all.map((s) => [s.uid, s.key ?? newKey(s.name, used, "step")]));
}

/** After saving, new steps keep the keys that were sent for them. */
export function withKeys(steps: EditingStep[], keys = keysOf(steps)): EditingStep[] {
  return steps.map((s) => ({ ...s, key: keys.get(s.uid) ?? s.key, ways: s.ways.map((w) => ({ ...w, steps: withKeys(w.steps, keys) })) }));
}

export function toDefinition({ description, template, archive, steps }: WorkflowDraft): WorkflowDefinition {
  const keys = keysOf(steps);
  const row = (list: EditingStep[]): Step[] => list.map((s) => ({ key: keys.get(s.uid)!, name: s.name, type: s.type, ...settings(s, keys, row) }));
  return { description, template_id: template || null, archive, steps: row(steps) };
}

function settings(s: EditingStep, keys: Map<number, string>, row: (steps: EditingStep[]) => Step[]): Partial<Step> {
  switch (s.type) {
    case "wait":
      return s.until ? { until: s.until } : { days: Number(s.days) };
    case "choice":
    case "parallel":
      return {
        branches: s.ways.map((w, i) => ({
          name: w.name,
          ...(s.type === "choice" && i < s.ways.length - 1 && { if: w.conditions.map(toCondition) }),
          steps: row(w.steps),
        })),
      };
  }
  return {
    people: s.people.map(toRule),
    mode: s.mode,
    ...(s.mode === "quorum" && { quorum: Number(s.quorum) }),
    ...((s.allow_author || asksOwner(s)) && { allow_author: true }),
    ...(s.due_days && { due_days: Number(s.due_days) }),
    ...(s.due_days && s.escalate_to.length > 0 && { escalate_to: s.escalate_to.map(toRule) }),
    ...(s.type === "approval" && s.can_reject && { can_reject: true }),
    ...(s.type === "approval" && s.send_back && { send_back: s.send_back === "author" ? s.send_back : keys.get(s.send_back) }),
  };
}

/** The owner can only be asked if authors may take part. */
export const asksOwner = (s: EditingStep) => [...s.people, ...(s.due_days ? s.escalate_to : [])].some((r) => r.type === "owner");

function toRule({ type, id, up, field }: EditingRule): Rule {
  switch (type) {
    case "user":
    case "group":
      return { type, id };
    case "manager":
      return { type, ...(id && { id }), ...(up > 0 && { up }) };
    case "field":
      return { type, field };
  }
  return { type };
}

function toCondition({ about, is, values }: EditingCondition): Condition {
  const field = about.startsWith("field:") ? about.slice(6) : undefined;
  return { about: field === undefined ? (about as "department" | "classification") : "field", ...(field !== undefined && { field }), is, ...(needsValues(is) && { values }) };
}

export const needsValues = (is: Condition["is"]) => is !== "filled" && is !== "empty";

/** All steps with those inside of others, in the order of the definition. */
export const everyStep = (steps: EditingStep[]): EditingStep[] => steps.flatMap((s) => [s, ...(hasWays(s) ? s.ways.flatMap((w) => everyStep(w.steps)) : [])]);

export const hasWays = ({ type }: Pick<EditingStep, "type">) => type === "choice" || type === "parallel";

/** Changes the row in which a step stands; the other rows stay as they are. */
export function changeRow(steps: EditingStep[], uid: number, change: (row: EditingStep[], at: number) => EditingStep[]): EditingStep[] {
  const at = steps.findIndex((s) => s.uid === uid);
  if (at >= 0) {
    return change(steps, at);
  }
  return steps.map((s) => (s.ways.length === 0 ? s : { ...s, ways: s.ways.map((w) => ({ ...w, steps: changeRow(w.steps, uid, change) })) }));
}

export const changeStep = (steps: EditingStep[], uid: number, change: Partial<EditingStep>) => changeRow(steps, uid, (row, at) => row.with(at, { ...row[at]!, ...change }));
export const removeStep = (steps: EditingStep[], uid: number) => changeRow(steps, uid, (row, at) => row.toSpliced(at, 1));
export const moveStep = (steps: EditingStep[], uid: number, by: number) => changeRow(steps, uid, (row, at) => row.toSpliced(at, 1).toSpliced(at + by, 0, row[at]!));

/** Puts a step into a way, or without one into the row of the workflow itself. */
export const insertStep = (steps: EditingStep[], way: number | null, at: number, step: EditingStep): EditingStep[] =>
  way === null ? steps.toSpliced(at, 0, step) : steps.map((s) => ({ ...s, ways: s.ways.map((w) => ({ ...w, steps: w.uid === way ? w.steps.toSpliced(at, 0, step) : insertStep(w.steps, way, at, step) })) }));

/** Where a step stands: how many rows deep, at which place, and how many are in its row. */
export function placeOf(steps: EditingStep[], uid: number, depth = 1): { depth: number; at: number; of: number } | undefined {
  const at = steps.findIndex((s) => s.uid === uid);
  if (at >= 0) {
    return { depth, at, of: steps.length };
  }
  for (const w of steps.flatMap((s) => s.ways)) {
    const found = placeOf(w.steps, uid, depth + 1);
    if (found) {
      return found;
    }
  }
}

const whole = (text: string, most: number) => /^\d{1,3}$/.test(text) && Number(text) >= 1 && Number(text) <= most;
const ready = (r: EditingRule) => (r.type === "user" || r.type === "group" ? r.id !== "" : r.type !== "field" || r.field !== "");

function answered({ about, is, values }: EditingCondition, fields: Field[]): boolean {
  if (!about || !needsValues(is)) {
    return about !== "";
  }
  const kind = kindOf(about, fields);
  return values.length > 0 && (!["number", "decimal", "currency"].includes(kind) || /^-?\d{1,15}(\.\d{1,6})?$/.test(values[0]!)) && (kind !== "date" || values[0] !== "");
}

/** What is still missing in a step, or null. The API checks everything again. */
export function missing(s: EditingStep, back: EditingStep[], fields: Field[]): string | null {
  if (!s.name.trim()) {
    return "Give this step a name.";
  }
  if (s.type === "wait") {
    return s.until || whole(s.days, 365) ? null : "Say how many days to wait: 1 to 365.";
  }
  if (hasWays(s)) {
    if (s.ways.some((w) => !w.name.trim())) {
      return "Give every way a name.";
    }
    const open = s.type === "choice" && s.ways.slice(0, -1).find((w) => w.conditions.length === 0 || !w.conditions.every((c) => answered(c, fields)));
    return open ? `Complete the conditions of “${open.name}”.` : null;
  }
  if (s.people.length === 0 || !s.people.every(ready)) {
    return "Choose who does this step.";
  }
  if (s.mode === "quorum" && !whole(s.quorum, 100)) {
    return "Say how many people are needed: 1 to 100.";
  }
  if (s.due_days && !whole(s.due_days, 365)) {
    return "Give 1 to 365 days to answer, or leave it empty.";
  }
  if (s.due_days && !s.escalate_to.every(ready)) {
    return "Choose who decides when it is overdue.";
  }
  if (s.type === "approval" && !s.can_reject && !s.send_back) {
    return "Somebody who does not approve must be able to reject it or to send it back.";
  }
  return s.type === "approval" && typeof s.send_back === "number" && !back.some((b) => b.uid === s.send_back) ? "Choose again where it is sent back to. That step no longer comes before this one." : null;
}

/**
 * The steps to which each step can send a document back: reviews and approvals that come
 * before it, but not those on another way. The API decides in the same way.
 */
export function targets(steps: EditingStep[]): Map<number, EditingStep[]> {
  const out = new Map<number, EditingStep[]>();
  const walk = (row: EditingStep[], before: EditingStep[]) => {
    let back = before;
    for (const s of row) {
      out.set(s.uid, back);
      if (hasWays(s)) {
        s.ways.forEach((w) => walk(w.steps, back));
      } else if (s.type !== "wait") {
        back = [...back, s];
      }
    }
  };
  walk(steps, []);
  return out;
}

/** What can be asked about something of the document, in the words of its type. */
export function comparisons(kind: string): [Condition["is"], string][] {
  const filled: [Condition["is"], string][] = [["filled", "is filled in"], ["empty", "is empty"]];
  switch (kind) {
    case "classification":
      return [["one_of", "is"]];
    case "checkbox":
      return [["one_of", "is ticked"], ["none_of", "is not ticked"]];
    case "department":
    case "select":
    case "user":
    case "group":
      return [["one_of", "is one of"], ["none_of", "is none of"], ...filled];
    case "multi_select":
      return [["one_of", "has one of"], ["none_of", "has none of"], ...filled];
    case "number":
    case "decimal":
    case "currency":
      return [["at_least", "is at least"], ["more_than", "is more than"], ["at_most", "is at most"], ["less_than", "is less than"], ...filled];
    case "date":
      return [["at_least", "is on or after"], ["more_than", "is after"], ["at_most", "is on or before"], ["less_than", "is before"], ...filled];
  }
  return filled;
}

export const kindOf = (about: string, fields: Field[]) => (about.startsWith("field:") ? (fields.find((f) => f.key === about.slice(6))?.type ?? "") : about);

/** Names of what a workflow points to. */
export type Names = { people: Record<string, string>; groups: Record<string, string>; departments: Record<string, string>; fields: Field[] };

export const gone = "somebody or something that no longer exists";

export function ruleText({ type, id, up = 0, field }: Rule, names: Names): string {
  switch (type) {
    case "user":
      return id ? (names.people[id] ?? gone) : "a person who is not chosen yet";
    case "group":
      return id ? `the group ${names.groups[id] ?? gone}` : "a group that is not chosen yet";
    case "owner":
      return "the owner of the document";
    case "field":
      return `the person in “${labelOf(field, names)}”`;
    case "manager": {
      const place = id ? (names.departments[id] ?? gone) : "the department of the document";
      return `the managers of ${up > 0 ? `the department ${up === 1 ? "one level" : `${up} levels`} above ${place}` : place}`;
    }
  }
}

const labelOf = (key: string | undefined, { fields }: Names) => fields.find((f) => f.key === key)?.label ?? key ?? "";

/** All conditions of a way as one sentence. */
export function conditionsText(conditions: Condition[], names: Names): string {
  const text = conditions.map((c) => conditionText(c, names)).join(" and ");
  return text.charAt(0).toUpperCase() + text.slice(1);
}

export function conditionText({ about, field, is, values = [] }: Condition, names: Names): string {
  if (about === "classification") {
    return values[0] === "confidential" ? "the document is confidential" : "everyone in the department can see it";
  }
  const kind = about === "field" ? kindOf(`field:${field}`, names.fields) : about;
  const what = about === "field" ? `“${labelOf(field, names)}”` : "the department";
  const single: Partial<Record<Condition["is"], string>> = kind !== "multi_select" && kind !== "checkbox" && values.length === 1 ? { one_of: "is", none_of: "is not" } : {};
  const how = single[is] ?? comparisons(kind).find(([value]) => value === is)?.[1] ?? is.replaceAll("_", " ");
  if (!needsValues(is) || (kind === "checkbox" && values.join() === "true")) {
    return `${what} ${how}`;
  }
  const known = { user: names.people, group: names.groups, department: names.departments }[kind];
  return `${what} ${how} ${values.map((v) => (known ? (known[v] ?? gone) : v)).join(", ") || "…"}`;
}

/** Everything about a step in short sentences. nameOf finds the name of another step. */
export function describe(s: Step, names: Names, nameOf: (key: string) => string): string[] {
  const people = (rules: Rule[] = []) => list(rules.map((r) => ruleText(r, names)));
  const out: string[] = [];
  if (s.type === "wait") {
    return [s.until ? `Until the day in “${labelOf(s.until, names)}”` : s.days === 1 ? "1 day" : `${s.days} days`];
  }
  if (s.people) {
    out.push(`Asks ${people(s.people)}`);
  }
  if (s.due_days) {
    out.push(`${s.due_days === 1 ? "1 day" : `${s.due_days} days`} to answer${s.escalate_to ? `, then one of these decides: ${people(s.escalate_to)}` : ""}`);
  }
  if (s.type === "approval") {
    const back = s.send_back && `sent back to ${s.send_back === "author" ? "the author" : `“${nameOf(s.send_back)}”`}`;
    out.push(`Can be ${[back, s.can_reject && "rejected"].filter(Boolean).join(" or ")}`);
  }
  return out;
}
