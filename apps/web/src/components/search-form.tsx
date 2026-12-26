"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useState, useTransition, type ReactNode } from "react";
import { comparisonOf, day, kinds, limits, moment, searchPath, type Comparison, type Search } from "@/lib/search";
import type { Field, Named } from "@/lib/types";
import { states } from "@/lib/workflow";
import { Reference, TimeInput, useHere, type Places } from "./field-inputs";
import styles from "./ui.module.css";

type Props = Places & {
  search: Search; // as in the address
  templates: (Named & { fields: Field[] })[];
  names: Record<string, string>; // of people, documents and tags in the address
  children: ReactNode; // the results
};

/** The words, everything that narrows the search down, and the results beside it. */
export function SearchForm({ search, templates, names, children, ...places }: Props) {
  const router = useRouter();
  const [busy, start] = useTransition();
  const [open, setOpen] = useState(false); // only counts on a narrow screen
  const address = searchPath(search);
  const [form, setForm] = useState({ address, ...search, other: search.owner !== undefined && search.owner !== "me" });
  if (form.address !== address) { // somebody went back, or followed a link
    setForm({ address, ...search, other: search.owner !== undefined && search.owner !== "me" });
  }
  const set = (change: Partial<typeof form>) => setForm((all) => ({ ...all, ...change }));
  const compare = (key: string, change: Comparison) => setForm((all) => ({ ...all, fields: { ...all.fields, [key]: { ...all.fields[key], ...change } } }));
  const count = limits(search);
  const template = templates.find((t) => t.id === form.template);
  const fields = template?.fields ?? [];

  function submit(event: React.SyntheticEvent) {
    event.preventDefault();
    setOpen(false);
    start(() => router.push(searchPath(form)));
  }
  const select = (label: string, name: "department" | "template" | "classification" | "kind" | "workflow" | "sort", options: Named[], none: string) => (
    <label className={styles.field}>
      {label}
      <select value={form[name] ?? ""} onChange={({ target: { value } }) => set({ [name]: value })}>
        <option value="">{none}</option>
        {form[name] && !options.some((o) => o.id === form[name]) && <option value={form[name]}>One that is not here any more</option>}
        {options.map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}
      </select>
    </label>
  );
  const named = (list: Record<string, string>) => Object.entries(list).map(([id, name]) => ({ id, name }));

  return (
    <>
      <form role="search" className={`${styles.finder} ${styles.large}`} onSubmit={submit}>
        <input type="search" name="q" maxLength={500} aria-label="Words" placeholder="Words, a number or a name" value={form.q ?? ""} onChange={({ target: { value } }) => set({ q: value })} />
        <button className={styles.primary} aria-disabled={busy}>Search</button>
      </form>
      <div className={styles.split}>
        <div className={styles.places}>
          <button type="button" className={styles.quiet} aria-expanded={open} onClick={() => setOpen(!open)}>Narrow down{count > 0 && ` (${count})`}</button>
          <form className={styles.narrow} data-open={open || undefined} aria-label="Narrow down" onSubmit={submit}>
            {select("Order", "sort", [{ id: "newest", name: "Newest first" }, { id: "oldest", name: "Oldest first" }], "Best match first")}
            {select("Kind of file", "kind", named(kinds), "Any")}
            {places.departments.length > 0 && select("Department", "department", places.departments.map(({ id, path }) => ({ id, name: path })), "Any or none")}
            <label className={styles.field}>
              Owner
              <select value={form.other ? "other" : (form.owner ?? "")} onChange={({ target: { value } }) => set({ other: value === "other", owner: value === "me" ? "me" : "" })}>
                <option value="">Anyone</option>
                <option value="me">Me</option>
                <option value="other">Somebody else</option>
              </select>
            </label>
            {form.other && <Reference key={`${address} owner`} type="user" label="Name of the owner" input={form.owner ?? ""} hint={null} name={names[search.owner ?? ""]} onChange={(owner) => set({ owner })} />}
            <Reference key={`${address} tag`} type="tag" label="Tag" input={form.tag ?? ""} hint={null} name={names[search.tag ?? ""]} onChange={(tag) => set({ tag })} />
            <fieldset className={styles.range}>
              <legend>Added</legend>
              <DayInput label="from" value={form.created_from} onChange={(created_from) => set({ created_from })} />
              <DayInput label="to" after value={form.created_before} onChange={(created_before) => set({ created_before })} />
            </fieldset>
            {select("Workflow", "workflow", named(states), "Any or none")}
            {select("Seen by", "classification", [{ id: "internal", name: "Everyone in the department" }, { id: "confidential", name: "Confidential" }], "Any")}
            {(templates.length > 0 || form.template) && select("Template", "template", templates, "Any or none")}
            {fields.map((f) => <Compare key={`${address} ${form.template} ${f.key}`} field={f} is={form.fields[f.key] ?? {}} names={names} onChange={(change) => compare(f.key, change)} {...places} />)}
            {fields.some((f) => !comparisonOf(f)) && <p className={styles.hint}>What was written into {fields.filter((f) => !comparisonOf(f)).map((f) => f.label).join(", ")} is found with words, in the field above.</p>}
            <div className={styles.actions}>
              <button className={styles.quiet} aria-disabled={busy}>Apply</button>
              {count > 0 && <Link href={searchPath({ q: search.q, sort: search.sort })}>Remove all limits</Link>}
            </div>
          </form>
        </div>
        <section aria-labelledby="results" aria-busy={busy}>{children}</section>
      </div>
    </>
  );
}

/** A day for the reader; the address has the moment when it begins or ends. */
export function DayInput({ label, value, after, onChange }: { label: string; value: string | undefined; after?: boolean; onChange: (moment: string) => void }) {
  const here = useHere();
  return (
    <label className={styles.field}>
      {label}
      <input type="date" max="9999-12-30" value={here ? day(value, after) : ""} onChange={(event) => onChange(moment(event.target.value, after))} />
    </label>
  );
}

type CompareProps = Places & { field: Field; is: Comparison; names: Record<string, string>; onChange: (change: Comparison) => void };

/** Compares one field of the template. */
function Compare({ field, is, names, departments, groups, onChange }: CompareProps) {
  const { type, options = [] } = field;
  const how = comparisonOf(field);
  if (how === null) {
    return null;
  }
  if (how === "between") {
    const input = (side: "from" | "to") => {
      const value = is[side] ?? "";
      const step = type === "number" ? 1 : 10 ** -(field.decimals ?? 0);
      return (
        <label className={styles.field}>
          {side}
          {type === "datetime" && <TimeInput input={value} onChange={(text) => onChange({ [side]: text })} />}
          {type === "date" && <input type="date" max="9999-12-31" value={value} onChange={(event) => onChange({ [side]: event.target.value })} />}
          {type !== "datetime" && type !== "date" && <input type="number" step={step} value={value} onChange={(event) => onChange({ [side]: event.target.value })} />}
        </label>
      );
    };
    return (
      <fieldset className={styles.range}>
        <legend>{field.label}{type === "currency" && `, ${field.currency}`}</legend>
        {input("from")}
        {input("to")}
      </fieldset>
    );
  }
  if (type === "user" || type === "document") {
    return <Reference type={type} label={field.label} input={is.is ?? ""} hint={null} name={names[is.is ?? ""]} onChange={(id) => onChange({ is: id })} />;
  }
  const choices =
    type === "checkbox" ? [{ id: "true", name: "Yes" }, { id: "false", name: "No" }]
    : type === "department" ? departments.map(({ id, path }) => ({ id, name: path }))
    : type === "group" ? groups
    : options.map((name) => ({ id: name, name }));
  return (
    <label className={styles.field}>
      {field.label}
      <select value={is.is ?? ""} onChange={(event) => onChange({ is: event.target.value })}>
        <option value="">Any</option>
        {is.is && !choices.some((c) => c.id === is.is) && <option value={is.is}>{names[is.is] ?? is.is}</option>}
        {choices.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
      </select>
    </label>
  );
}
