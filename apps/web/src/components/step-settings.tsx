import type { Condition, Field, FieldType, Rule, Step } from "@/lib/types";
import { asksOwner, comparisons, gone, hasWays, kindOf, needsValues, newCondition, newRule, newWay, withType, type EditingCondition, type EditingRule, type EditingStep, type EditingWay, type Names, type Uid } from "@/lib/workflow-draft";
import { useState } from "react";
import { Reference, type Places } from "./field-inputs";
import { PersonField } from "./person-field";
import styles from "./ui.module.css";

const types: Record<Step["type"], string> = {
  approval: "Approval: people say yes or no",
  review: "Review: people look at it",
  choice: "Choice: depends on the document",
  parallel: "Several ways at the same time",
  wait: "Waiting time",
};

const modes: Record<NonNullable<Step["mode"]>, string> = {
  any: "One of them is enough",
  all: "All of them",
  in_order: "All of them, one after the other",
  quorum: "A certain number of them",
};

type Known = Places & { names: Names; uid: Uid; onPerson: (id: string, name: string) => void };
type Props = Known & {
  step: EditingStep;
  back: EditingStep[]; // where it can be sent back to
  nested: boolean; // whether other steps can be inside of it
  onChange: (change: Partial<EditingStep>) => void;
};

/** All settings of one step. */
export function StepSettings({ step: s, back, nested, onChange, ...known }: Props) {
  const { fields } = known.names;
  const people = s.type === "approval" || s.type === "review";
  const owner = asksOwner(s);
  const lost = typeof s.send_back === "number" && !back.some((b) => b.uid === s.send_back);
  const dates = fields.filter((f) => f.type === "date" || f.type === "datetime");
  return (
    <>
      <label className={styles.field}>
        Name of the step
        <input value={s.name} maxLength={100} autoComplete="off" placeholder="Legal check" onChange={(event) => onChange({ name: event.target.value })} />
      </label>
      <label className={styles.field}>
        What happens
        <select value={s.type} onChange={(event) => onChange(withType(s, event.target.value as Step["type"], known.uid))}>
          {Object.entries(types).filter(([type]) => nested || !hasWays({ type: type as Step["type"] })).map(([type, name]) => <option key={type} value={type}>{name}</option>)}
        </select>
      </label>
      {people && (
        <>
          <Rules title="Who does it" rules={s.people} least={1} onChange={(rules) => onChange({ people: rules })} {...known} />
          <label className={styles.field}>
            How many of them must answer
            <select value={s.mode} onChange={(event) => onChange({ mode: event.target.value as EditingStep["mode"] })}>
              {Object.entries(modes).map(([mode, name]) => <option key={mode} value={mode}>{name}</option>)}
            </select>
          </label>
          {s.mode === "quorum" && <Days label="Number of people" value={s.quorum} most={100} onChange={(quorum) => onChange({ quorum })} />}
          <div>
            <label className={styles.check}>
              <input type="checkbox" checked={s.allow_author || owner} disabled={owner} onChange={(event) => onChange({ allow_author: event.target.checked })} /> People may decide about their own document
            </label>
            <small className={styles.hint}>This means the owner of the document and whoever started the workflow. Otherwise they are left out.</small>
          </div>
          {s.type === "approval" && (
            <>
              <h3 className={styles.part}>If somebody does not approve</h3>
              <label className={styles.field}>
                Send it back to
                <select value={s.send_back} onChange={(event) => onChange({ send_back: event.target.value === "" || event.target.value === "author" ? event.target.value : Number(event.target.value) })}>
                  <option value="">Not possible</option>
                  <option value="author">The author, for corrections</option>
                  {lost && <option value={s.send_back}>A step that no longer comes before</option>}
                  {back.map((b) => <option key={b.uid} value={b.uid}>The step “{b.name || "New step"}”</option>)}
                </select>
              </label>
              <label className={styles.check}>
                <input type="checkbox" checked={s.can_reject} onChange={(event) => onChange({ can_reject: event.target.checked })} /> They can reject it, which ends the workflow
              </label>
            </>
          )}
          <Days label="Days to answer (optional)" value={s.due_days} most={365} onChange={(due_days) => onChange({ due_days })} />
          {s.due_days && <Rules title="Who decides when it is overdue" hint="One of them then decides for the whole step. Without anybody here it is only marked as overdue." rules={s.escalate_to} least={0} onChange={(rules) => onChange({ escalate_to: rules })} {...known} />}
        </>
      )}
      {s.type === "wait" && (
        <>
          {(dates.length > 0 || s.until) && (
            <label className={styles.field}>
              How long
              <select value={s.until} onChange={(event) => onChange({ until: event.target.value })}>
                <option value="">A number of days</option>
                {s.until && !dates.some((f) => f.key === s.until) && <option value={s.until}>Until the day in a field that no longer exists</option>}
                {dates.map((f) => <option key={f.key} value={f.key}>Until the day in “{f.label}”</option>)}
              </select>
            </label>
          )}
          {!s.until && <Days label="Days to wait" value={s.days} most={365} onChange={(days) => onChange({ days })} />}
        </>
      )}
      {hasWays(s) && <Ways step={s} onChange={(ways) => onChange({ ways })} {...known} />}
    </>
  );
}

const Days = ({ label, value, most, onChange }: { label: string; value: string; most: number; onChange: (value: string) => void }) => (
  <label className={styles.field}>{label}<input type="number" min={1} max={most} step={1} value={value} onChange={(event) => onChange(event.target.value)} /></label>
);

type RulesProps = Known & { title: string; hint?: string; rules: EditingRule[]; least: number; onChange: (rules: EditingRule[]) => void };

function Rules({ title, hint, rules, least, onChange, ...known }: RulesProps) {
  return (
    <fieldset className={styles.group}>
      <legend>{title}</legend>
      {hint && <small className={styles.hint}>{hint}</small>}
      {rules.map((r, i) => (
        <div key={r.uid} className={styles.entry} role="group" aria-label={`${title}, ${i + 1}`}>
          <RuleInputs rule={r} onChange={(change) => onChange(rules.with(i, { ...r, ...change }))} {...known} />
          {rules.length > least && <button type="button" className={styles.quiet} aria-label={`Remove ${title.toLowerCase()}, ${i + 1}`} onClick={() => onChange(rules.toSpliced(i, 1))}>Remove</button>}
        </div>
      ))}
      {rules.length < 20 && <button type="button" className={styles.offer} onClick={() => onChange([...rules, newRule(known.uid)])}>{rules.length === 0 ? "Add somebody" : "Add somebody else"}</button>}
    </fieldset>
  );
}

function RuleInputs({ rule: r, departments, groups, names, onPerson, onChange }: Known & { rule: EditingRule; onChange: (change: Partial<EditingRule>) => void }) {
  const persons = names.fields.filter((f) => f.type === "user");
  const kinds: [Rule["type"], string][] = [["user", "A person"], ["group", "Everybody in a group"], ["manager", "The managers of a department"], ["owner", "The owner of the document"]];
  if (persons.length > 0 || r.type === "field") {
    kinds.push(["field", "The person in a field"]);
  }
  return (
    <>
      <label className={styles.field}>
        Who
        <select value={r.type} onChange={(event) => onChange({ type: event.target.value as Rule["type"], id: "", up: 0, field: "" })}>
          {kinds.map(([type, name]) => <option key={type} value={type}>{name}</option>)}
        </select>
      </label>
      {r.type === "user" && <Reference type="user" label="Person" input={r.id} name={names.people[r.id]} hint={null} onChange={(id, name) => { if (id && name) { onPerson(id, name); } onChange({ id }); }} />}
      {r.type === "group" && <Pick label="Group" first="Choose" value={r.id} items={groups} onChange={(id) => onChange({ id })} />}
      {r.type === "field" && <Pick label="Field" first="Choose" value={r.field} items={persons.map((f) => ({ id: f.key, name: f.label }))} onChange={(field) => onChange({ field })} />}
      {r.type === "manager" && (
        <>
          <Pick label="Department" first="The one of the document" value={r.id} items={departments.map(({ id, path }) => ({ id, name: path }))} onChange={(id) => onChange({ id })} />
          <label className={styles.field}>
            Level
            <select value={r.up} onChange={(event) => onChange({ up: Number(event.target.value) })}>
              {[0, 1, 2, 3, ...(r.up > 3 ? [r.up] : [])].map((up) => <option key={up} value={up}>{["That department", "One level above it"][up] ?? `${up} levels above it`}</option>)}
            </select>
            <small className={styles.hint}>If nobody there can do it, the next higher level is asked.</small>
          </label>
        </>
      )}
    </>
  );
}

type PickProps = { label: string; first: string; value: string; items: { id: string; name: string }[]; onChange: (id: string) => void };

const Pick = ({ label, first, value, items, onChange }: PickProps) => (
  <label className={styles.field}>
    {label}
    <select value={value} onChange={(event) => onChange(event.target.value)}>
      <option value="">{first}</option>
      {value && !items.some((i) => i.id === value) && <option value={value}>No longer exists</option>}
      {items.map((i) => <option key={i.id} value={i.id}>{i.name}</option>)}
    </select>
  </label>
);

function Ways({ step: { type, ways }, onChange, ...known }: Known & { step: EditingStep; onChange: (ways: EditingWay[]) => void }) {
  const choice = type === "choice";
  const last = ways.length - 1;
  const change = (i: number, part: Partial<EditingWay>) => onChange(ways.with(i, { ...ways[i]!, ...part }));
  const add = () => onChange(ways.toSpliced(choice ? last : ways.length, 0, newWay(known.uid, type)));
  return (
    <div className={styles.group} role="group" aria-label="Ways">
      <h3 className={styles.part}>Ways</h3>
      <small className={styles.hint}>{choice ? "The first way whose conditions all fit is taken, from top to bottom." : "All ways begin together. The workflow goes on when all are done."} You add their steps in the plan.</small>
      {ways.map((w, i) => {
        const other = choice && i === last;
        const name = w.name || `way ${i + 1}`;
        return (
          <div key={w.uid} className={styles.entry} role="group" aria-label={`Way ${i + 1}`}>
            <label className={styles.field}>
              {other ? "Name of the way for all other documents" : `Name of way ${i + 1}`}
              <input value={w.name} maxLength={100} autoComplete="off" onChange={(event) => change(i, { name: event.target.value })} />
            </label>
            {choice && !other && <Conditions conditions={w.conditions} onChange={(conditions) => change(i, { conditions })} {...known} />}
            {!other && (
              <div className={styles.offers}>
                {choice && i > 0 && <button type="button" className={styles.quiet} aria-label={`Move ${name} up`} onClick={() => onChange(ways.with(i, ways[i - 1]!).with(i - 1, w))}>Move up</button>}
                {ways.length > 2 && <button type="button" className={styles.quiet} aria-label={`Remove ${name} with its steps`} onClick={() => onChange(ways.toSpliced(i, 1))}>Remove way{w.steps.length > 0 && " and its steps"}</button>}
              </div>
            )}
          </div>
        );
      })}
      {ways.length < 10 && <button type="button" className={styles.offer} onClick={add}>Add a way</button>}
    </div>
  );
}

function Conditions({ conditions, onChange, ...known }: Known & { conditions: EditingCondition[]; onChange: (conditions: EditingCondition[]) => void }) {
  return (
    <>
      {conditions.map((c, i) => (
        <fieldset key={c.uid} className={styles.condition}>
          <legend>{i === 0 ? "Only if" : "and if"}</legend>
          <ConditionInputs condition={c} onChange={(change) => onChange(conditions.with(i, { ...c, ...change }))} {...known} />
          {conditions.length > 1 && <button type="button" className={styles.quiet} aria-label={`Remove condition ${i + 1}`} onClick={() => onChange(conditions.toSpliced(i, 1))}>Remove condition</button>}
        </fieldset>
      ))}
      {conditions.length < 20 && <button type="button" className={styles.offer} onClick={() => onChange([...conditions, newCondition(known.uid)])}>Add a condition</button>}
    </>
  );
}

const initial: Record<string, string[]> = { checkbox: ["true"], classification: ["confidential"] };

function ConditionInputs({ condition: { about, is, values }, onChange, ...known }: Known & { condition: EditingCondition; onChange: (change: Partial<EditingCondition>) => void }) {
  const { fields } = known.names;
  const kind = kindOf(about, fields);
  const possible = comparisons(kind);
  const field = fields.find((f) => `field:${f.key}` === about);
  return (
    <>
      <label className={styles.field}>
        What counts
        <select value={about} onChange={(event) => { const next = kindOf(event.target.value, fields); onChange({ about: event.target.value, is: comparisons(next)[0]![0], values: initial[next] ?? [] }); }}>
          <option value="" disabled>Choose</option>
          <option value="department">Department of the document</option>
          <option value="classification">Who can see the document</option>
          {about.startsWith("field:") && !field && <option value={about}>A field that no longer exists</option>}
          {fields.length > 0 && <optgroup label="Fields">{fields.map((f) => <option key={f.key} value={`field:${f.key}`}>{f.label}</option>)}</optgroup>}
        </select>
      </label>
      {about && (
        <label className={styles.field}>
          Comparison
          <select value={is} onChange={(event) => onChange({ is: event.target.value as Condition["is"], values: needsValues(is) ? values : (initial[kind] ?? []) })}>
            {!possible.some(([value]) => value === is) && <option value={is}>{is.replaceAll("_", " ")}</option>}
            {possible.map(([value, name]) => <option key={value} value={value}>{name}</option>)}
          </select>
        </label>
      )}
      {about && needsValues(is) && <ValueInputs kind={kind} field={field} values={values} onChange={(next) => onChange({ values: next })} {...known} />}
    </>
  );
}

/** What a condition compares with: one value, or a list of them. */
function ValueInputs({ kind, field, values, departments, groups, names, onPerson, onChange }: Known & { kind: string; field?: Field; values: string[]; onChange: (values: string[]) => void }) {
  const [round, setRound] = useState(0); // an empty field after each person
  const without = (v: string) => values.filter((other) => other !== v);
  switch (kind as FieldType | "classification" | "") {
    case "checkbox":
    case "":
      return null;
    case "classification":
      return (
        <label className={styles.field}>
          Value
          <select value={values[0]} onChange={(event) => onChange([event.target.value])}>
            <option value="confidential">Confidential</option>
            <option value="internal">Everyone in the department</option>
          </select>
        </label>
      );
    case "select":
    case "multi_select":
      return (
        <fieldset className={styles.choices}>
          <legend>Values</legend>
          {[...new Set([...(field?.options ?? []), ...values])].map((o) => (
            <label key={o} className={styles.check}>
              <input type="checkbox" checked={values.includes(o)} onChange={(event) => onChange(event.target.checked ? [...values, o] : without(o))} /> {o}
            </label>
          ))}
        </fieldset>
      );
    case "department":
    case "group":
    case "user": {
      const items = kind === "group" ? groups : kind === "department" ? departments.map(({ id, path }) => ({ id, name: path })) : [];
      const known = kind === "user" ? names.people : Object.fromEntries(items.map((i) => [i.id, i.name]));
      const add = (id: string) => id && !values.includes(id) && onChange([...values, id]);
      return (
        <>
          {values.map((v) => (
            <span key={v} className={styles.chosen}>
              {known[v] ?? gone}
              <button type="button" className={styles.quiet} aria-label={`Remove ${known[v] ?? gone}`} onClick={() => onChange(without(v))}>Remove</button>
            </span>
          ))}
          {kind === "user" ? (
            <PersonField key={round} label="Add a person" required={false} onChoose={(id, name) => { if (id) { onPerson(id, name); add(id); setRound(round + 1); } }} />
          ) : (
            <Pick label={`Add a ${kind}`} first="Choose" value="" items={items.filter((i) => !values.includes(i.id))} onChange={add} />
          )}
          {kind === "department" && <small className={styles.hint}>Departments below them count too.</small>}
        </>
      );
    }
  }
  return (
    <label className={styles.field}>
      {field?.currency ? `Value, ${field.currency}` : "Value"}
      <input type={kind === "date" ? "date" : "number"} step={kind === "date" ? undefined : "any"} max={kind === "date" ? "9999-12-31" : undefined} value={values[0] ?? ""} onChange={(event) => onChange(event.target.value ? [event.target.value] : [])} />
    </label>
  );
}
