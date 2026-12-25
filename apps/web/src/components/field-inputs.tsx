"use client";

import { useId, useState, useSyncExternalStore } from "react";
import { shown, type Inputs } from "@/lib/fields";
import { call } from "@/lib/form";
import type { Document, Field, Named, Page } from "@/lib/types";
import { Lookup } from "./lookup";
import { PersonField } from "./person-field";
import styles from "./ui.module.css";

/** What the fields of a template can point to. */
export type Places = { departments: { id: string; path: string }[]; groups: Named[] };

type Props = Places & {
  fields: Field[];
  inputs: Inputs;
  onChange: (key: string, input: Inputs[string]) => void;
  references?: Record<string, string>; // names of what was saved
};

/** The fields of a template to fill in. They have no names: the owner of the inputs sends them. */
export function FieldInputs({ fields, inputs, onChange, ...rest }: Props) {
  return shown(fields, inputs).map((f) => <FieldInput key={`${f.key} ${f.type}`} field={f} input={inputs[f.key] ?? ""} onChange={(input) => onChange(f.key, input)} {...rest} />);
}

type InputProps = Omit<Props, "fields" | "inputs" | "onChange"> & { field: Field; input: Inputs[string]; onChange: (input: Inputs[string]) => void };

function FieldInput({ field, input, onChange, departments, groups, references }: InputProps) {
  const help = useId();
  const { type, required, options = [] } = field;
  const label = required ? field.label : `${field.label} (optional)`;
  const hint = field.help && <small id={help} className={styles.hint}>{field.help}</small>;
  const common = { value: String(input), required, "aria-describedby": hint ? help : undefined, autoComplete: "off" };
  const on = (event: { target: { value: string } }) => onChange(event.target.value);
  const text = (more: React.InputHTMLAttributes<HTMLInputElement>) => <Labelled label={label} hint={hint}><input {...common} onChange={on} {...more} /></Labelled>;
  const choice = (list: { id: string; name: string }[]) => (
    <Labelled label={label} hint={hint}>
      <select {...common} onChange={on}>
        <option value="">{required ? "Choose" : "None"}</option>
        {input !== "" && !list.some((c) => c.id === input) && <option value={String(input)}>{references?.[String(input)] ?? "No longer exists"}</option>}
        {list.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
      </select>
    </Labelled>
  );

  switch (type) {
    case "text":
      return text({ maxLength: field.max_length || 1000 });
    case "textarea":
      return <Labelled label={label} hint={hint}><textarea {...common} rows={4} maxLength={field.max_length || 5000} onChange={on} /></Labelled>;
    case "number":
      return text({ type: "number", step: 1, min: field.min, max: field.max });
    case "decimal":
    case "currency":
      return (
        <Labelled label={type === "currency" ? `${label}, ${field.currency}` : label} hint={hint}>
          <input {...common} type="number" step={10 ** -(field.decimals ?? 0)} min={field.min} max={field.max} onChange={on} />
        </Labelled>
      );
    case "date":
      return text({ type: "date", min: field.min, max: field.max || "9999-12-31" });
    case "datetime":
      return <Labelled label={label} hint={hint}><TimeInput input={String(input)} required={required} hint={common["aria-describedby"]} onChange={onChange} /></Labelled>;
    case "select":
      return choice(options.map((name) => ({ id: name, name })));
    case "department":
      return choice(departments.map(({ id, path }) => ({ id, name: path })));
    case "group":
      return choice(groups);
    case "checkbox":
      return (
        <div>
          <label className={styles.check}>
            <input type="checkbox" checked={input === true} required={required} aria-describedby={common["aria-describedby"]} onChange={(event) => onChange(event.target.checked)} /> {field.label}
          </label>
          {hint}
        </div>
      );
    case "multi_select": {
      const chosen = Array.isArray(input) ? input : [];
      return (
        <fieldset className={styles.choices} aria-describedby={common["aria-describedby"]}>
          <legend>{label}</legend>
          {options.map((o) => (
            <label key={o} className={styles.check}>
              <input type="checkbox" checked={chosen.includes(o)} onChange={(event) => onChange(event.target.checked ? [...chosen, o] : chosen.filter((c) => c !== o))} /> {o}
            </label>
          ))}
          {hint}
        </fieldset>
      );
    }
    case "user":
    case "document":
      return <Reference type={type} label={label} input={String(input)} required={required} hint={hint} help={common["aria-describedby"]} name={references?.[String(input)]} onChange={onChange} />;
  }
}

/** The hint stays outside of the label, or it would be read as a part of the name. */
const Labelled = ({ label, hint, children }: { label: string; hint: React.ReactNode; children: React.ReactNode }) => (
  <div className={styles.field}>
    <label>{label}{children}</label>
    {hint}
  </div>
);

/** Shows the saved person or document until somebody wants another one. */
export function Reference({ type, label, input, required = false, hint, help, name, onChange }: {
  type: "user" | "document" | "tag"; label: string; input: string; required?: boolean; hint: React.ReactNode; help?: string; name?: string; onChange: (input: string, name?: string) => void;
}) {
  const [saved, setSaved] = useState(input);
  if (saved) {
    return (
      <div className={styles.field}>
        {label}
        <span className={styles.chosen}>
          {name ?? (type === "document" ? "A document that you cannot see" : "No longer exists")}
          <button type="button" className={styles.quiet} aria-label={`Change ${label}`} onClick={() => { setSaved(""); onChange(""); }}>Change</button>
        </span>
        {hint}
      </div>
    );
  }
  const common = { label, required, hint: help, onChoose: onChange };
  return (
    <div className={styles.field}>
      {type === "user" && <PersonField {...common} />}
      {type === "document" && <Lookup {...common} find={documents} placeholder="Type a title or number" problem="Choose a document from the list." />}
      {type === "tag" && <Lookup {...common} find={tags} placeholder="Type a tag" problem="Choose a tag from the list." />}
      {hint}
    </div>
  );
}

async function documents(text: string) {
  const { data } = await call<Page<"documents", Document>>("GET", `/documents?limit=20&q=${encodeURIComponent(text)}`);
  return data?.documents.map((d) => ({ id: d.id, value: d.number, name: d.title }));
}

async function tags(text: string) {
  const { data } = await call<Page<"tags", Named>>("GET", `/tags?limit=20&q=${encodeURIComponent(text)}`);
  return data?.tags.map((t) => ({ id: t.id, value: t.name, name: "" }));
}

const never = () => () => {};

/** Whether this runs in the browser: the server does not know the time zone of the reader. */
export const useHere = () => useSyncExternalStore(never, () => true, () => false);

/** Times are saved in UTC and shown in the time zone of the reader. */
export function TimeInput({ input, required, hint, onChange }: { input: string; required?: boolean; hint?: string; onChange: (input: string) => void }) {
  const here = useHere();
  const local = here && input ? new Date(Date.parse(input) - new Date(input).getTimezoneOffset() * 60_000).toISOString().replace(/(:00)?\.000Z$/, "") : "";
  return (
    <input
      type="datetime-local"
      max="9999-12-31T23:59"
      value={local}
      required={required}
      aria-describedby={hint}
      onChange={({ target: { value } }) => onChange(value ? new Date(value).toISOString().replace(".000Z", "Z") : "")}
    />
  );
}
