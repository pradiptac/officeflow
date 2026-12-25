"use client";

import { useRouter } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import { defaults, typeNames, type Inputs } from "@/lib/fields";
import { call, lines, unknownProblem } from "@/lib/form";
import { hasDefault, newField, toDefinition, toDraft, type Draft, type Editing } from "@/lib/template";
import type { Definition, FieldType, Named, Template } from "@/lib/types";
import { FieldInputs, type Places } from "./field-inputs";
import { TagField } from "./tag-field";
import styles from "./ui.module.css";

const empty: Definition = { description: "", classification: "internal", tags: [], workflow: null, fields: [] };

const start = (t: Template) => ({ name: t.name, code: t.code ?? "", draft: toDraft(t.draft ?? t.definition ?? empty, t.suggested_tags ?? []) });

/**
 * Changes a template. The name, the code and whether it is offered count at once; the rest
 * is a draft until it is published.
 */
export function TemplateEditor({ template: loaded, workflows, ...places }: Places & { template: Template; workflows: Named[] }) {
  const router = useRouter();
  const [template, setTemplate] = useState(loaded); // as the server knows it
  const [form, setForm] = useState(() => start(loaded));
  const [dirty, setDirty] = useState(false);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(null);
  const [opened, setOpened] = useState(0); // the field that was just added
  const uid = useRef(1000);
  const element = useRef<HTMLFormElement>(null);
  const publishing = useRef<HTMLDialogElement>(null);
  const { draft } = form;
  const keys = template.keys ?? {};
  const path = `/document-templates/${template.id}`;

  useEffect(() => {
    if (!dirty) {
      return;
    }
    const ask = (event: BeforeUnloadEvent) => event.preventDefault();
    const askLink = (event: MouseEvent) => {
      const link = (event.target as Element).closest?.("a[href]");
      if (link && !window.confirm("Leave without saving your changes?")) {
        event.preventDefault();
        event.stopPropagation();
      }
    };
    window.addEventListener("beforeunload", ask);
    document.addEventListener("click", askLink, true);
    return () => {
      window.removeEventListener("beforeunload", ask);
      document.removeEventListener("click", askLink, true);
    };
  }, [dirty]);

  function edit(change: Partial<typeof form>) {
    setForm((all) => ({ ...all, ...change }));
    setDirty(true);
    setResult(null);
  }
  const editDraft = (change: Partial<Draft>) => edit({ draft: { ...draft, ...change } });
  const editField = (id: number, change: Partial<Editing>) => editDraft({ fields: draft.fields.map((f) => (f.uid === id ? { ...f, ...change } : f)) });

  function add() {
    const field = newField(++uid.current);
    editDraft({ fields: [...draft.fields, field] });
    setOpened(field.uid);
  }

  function move(id: number, by: number) {
    const fields = [...draft.fields];
    const at = fields.findIndex((f) => f.uid === id);
    const [field] = fields.splice(at, 1);
    fields.splice(at + by, 0, field!);
    editDraft({ fields });
  }

  function remove(id: number) {
    editDraft({ fields: draft.fields.filter((f) => f.uid !== id).map((f) => (f.show_if?.uid === id ? { ...f, show_if: null } : f)) });
  }

  /** Does the steps one after the other and then shows what the server has made of them. */
  async function run(done: string, ...steps: ((revision: number) => [method: string, path: string, body: object])[]) {
    if (busy) {
      return;
    }
    setBusy(true);
    setResult(null);
    let problem: string | undefined;
    let worked = 0;
    while (worked < steps.length && (problem = (await call(...steps[worked]!(template.revision + worked))).problem) === undefined) {
      worked++;
    }
    const now = await call<Template>("GET", path);
    if (now.data && worked > 0) { // otherwise what was entered must not get lost
      setTemplate(now.data);
      setForm(start(now.data));
      setDirty(false);
    }
    setBusy(false);
    setResult(problem === undefined && now.data ? { ok: true, text: done } : { ok: false, text: problem ?? now.problem ?? unknownProblem });
    router.refresh();
  }

  const save = (revision: number): [string, string, object] => ["PATCH", path, { revision, name: form.name, code: form.code.trim().toUpperCase() || null, draft: toDefinition(draft, keys) }];
  const publish = (revision: number): [string, string, object] => ["POST", `${path}/publish`, { revision }];

  function onSubmit(event: React.SyntheticEvent<HTMLFormElement>) {
    event.preventDefault();
    void run("Draft saved.", save);
  }

  function askToPublish() {
    // A closed field cannot tell what is wrong with it.
    element.current?.querySelectorAll("details").forEach((d) => (d.open ||= d.querySelector(":invalid") !== null));
    if (element.current?.reportValidity()) {
      publishing.current?.showModal();
    }
  }

  const open = template.has_draft || dirty;
  return (
    <>
      <div className={styles.status}>
        {template.version === null ? <span className={styles.mark}>Not published yet</span> : <span className={styles.mark}>Version {template.version} is in use</span>}
        {template.version !== null && open && <span className={styles.mark}>Has unpublished changes</span>}
        {!template.active && <span className={styles.mark} data-tone="bad">Switched off</span>}
      </div>
      <div className={styles.sheets}>
        <form ref={element} onSubmit={onSubmit} className={styles.form} onInvalidCapture={(event) => (event.target as Element).closest("details")?.setAttribute("open", "")}>
          <label className={styles.field}>
            Name
            <input value={form.name} onChange={(event) => edit({ name: event.target.value })} required maxLength={200} autoComplete="off" />
          </label>
          <label className={styles.field}>
            Code in document numbers (optional)
            <input value={form.code} onChange={(event) => edit({ code: event.target.value })} maxLength={10} pattern="[A-Za-z0-9]+" title="Letters and digits" autoComplete="off" />
            <small className={styles.hint}>Used where the format in the settings says {"{template}"}. Name and code count as soon as you save.</small>
          </label>
          <label className={styles.field}>
            Description (optional)
            <textarea value={draft.description} onChange={(event) => editDraft({ description: event.target.value })} rows={2} maxLength={1000} />
          </label>
          <label className={styles.field}>
            Who can see new documents at first
            <select value={draft.classification} onChange={(event) => editDraft({ classification: event.target.value as Definition["classification"] })}>
              <option value="internal">Everyone in the department</option>
              <option value="confidential">Confidential: only owner, managers and people with a role</option>
            </select>
          </label>
          <TagField label="Suggested tags" tags={draft.tags} onChange={(tags) => editDraft({ tags })} />
          {(workflows.length > 0 || draft.workflow) && (
            <label className={styles.field}>
              Suggested workflow
              <select value={draft.workflow} onChange={(event) => editDraft({ workflow: event.target.value })}>
                <option value="">None</option>
                {draft.workflow && !workflows.some((w) => w.id === draft.workflow) && <option value={draft.workflow}>One that is switched off</option>}
                {workflows.map((w) => <option key={w.id} value={w.id}>{w.name}</option>)}
              </select>
              <small className={styles.hint}>It is already chosen when somebody starts a workflow for a document with this template. It does not start by itself.</small>
            </label>
          )}

          <h2 className={styles.heading}>Fields</h2>
          {draft.fields.length === 0 && <p>No fields yet. Without fields a template only gives new documents a code, tags and a visibility.</p>}
          <ol className={styles.fields}>
            {draft.fields.map((f, i) => (
              <li key={f.uid}>
                <details open={f.uid === opened || undefined}>
                  <summary>
                    <span>{f.label || "New field"}</span>
                    <small>{typeNames[f.type]}{f.required && ", required"}{f.show_if && ", not always shown"}</small>
                  </summary>
                  <FieldSettings field={f} earlier={draft.fields.slice(0, i)} fixedType={f.key !== undefined && f.key in keys} focus={f.uid === opened} places={places} onChange={(change) => editField(f.uid, change)} />
                  <div className={styles.actions}>
                    {i > 0 && <button type="button" className={styles.quiet} aria-label={`Move ${f.label} up`} onClick={() => move(f.uid, -1)}>Move up</button>}
                    {i < draft.fields.length - 1 && <button type="button" className={styles.quiet} aria-label={`Move ${f.label} down`} onClick={() => move(f.uid, 1)}>Move down</button>}
                    <button type="button" className={styles.quiet} aria-label={`Remove ${f.label || "this field"}`} onClick={() => remove(f.uid)}>Remove</button>
                  </div>
                </details>
              </li>
            ))}
          </ol>
          <button type="button" className={styles.quiet} onClick={add}>Add a field</button>

          <div className={styles.actions}>
            <button className={styles.primary} aria-disabled={busy}>Save draft</button>
            {open && <button type="button" className={styles.quiet} aria-disabled={busy} onClick={askToPublish}>Publish</button>}
            {template.version !== null && !dirty && (
              <button type="button" className={styles.quiet} aria-disabled={busy} onClick={() => void run(template.active ? "Switched off. Nobody can choose it for new documents." : "Switched on.", (revision) => ["PATCH", path, { revision, active: !template.active }])}>
                {template.active ? "Switch off" : "Switch on"}
              </button>
            )}
          </div>
          <p role="status" className={result?.ok === false ? styles.problem : styles.done}>{result?.text}</p>
        </form>
        <section aria-labelledby="preview" className={styles.preview}>
          <h2 id="preview">What people fill in</h2>
          <FormPreview key={template.revision} definition={toDefinition(draft, keys)} {...places} />
        </section>
      </div>
      <dialog ref={publishing} className={styles.dialog} aria-label="Publish this version?">
        <h2>Publish this version?</h2>
        <p>New documents use it from now on. Documents that exist already keep their version. A published version can never be changed, only followed by another one.</p>
        <div className={styles.actions}>
          <button
            type="button"
            className={styles.primary}
            onClick={() => {
              publishing.current?.close();
              void run("Published.", ...(dirty ? [save, publish] : [publish]));
            }}
          >
            Publish
          </button>
          <button type="button" className={styles.quiet} onClick={() => publishing.current?.close()}>Cancel</button>
        </div>
      </dialog>
    </>
  );
}

type SettingsProps = { field: Editing; earlier: Editing[]; fixedType: boolean; focus: boolean; places: Places; onChange: (change: Partial<Editing>) => void };

function FieldSettings({ field: f, earlier, fixedType, focus, places, onChange }: SettingsProps) {
  const text = (key: "label" | "help" | "max_length" | "pattern" | "min" | "max" | "decimals" | "currency", label: string, more: React.InputHTMLAttributes<HTMLInputElement> = {}) => (
    <label className={styles.field}>{label}<input value={f[key]} autoComplete="off" onChange={(event) => onChange({ [key]: event.target.value })} {...more} /></label>
  );
  const is = (...types: FieldType[]) => types.includes(f.type);
  const limit = is("date") ? { type: "date" } : { type: "number", step: is("number") ? 1 : "any" };
  const possible = earlier.filter((other) => ["select", "multi_select", "checkbox"].includes(other.type));
  const other = possible.find((o) => o.uid === f.show_if?.uid);
  const answers = other?.type === "checkbox" ? ["true", "false"] : lines(other?.options ?? "");
  // A default is entered with the field itself. It must not be required there.
  const [sample] = toDefinition({ description: "", classification: "internal", tags: [], workflow: "", fields: [{ ...f, show_if: null }] }, {}).fields;
  return (
    <div className={styles.form}>
      {text("label", "Name of the field", { required: true, maxLength: 100, autoFocus: focus })}
      <label className={styles.field}>
        Type
        <select value={f.type} disabled={fixedType} onChange={(event) => onChange({ type: event.target.value as FieldType, default: "", min: "", max: "" })}>
          {Object.entries(typeNames).map(([type, name]) => <option key={type} value={type}>{name}</option>)}
        </select>
        {fixedType && <small className={styles.hint}>The type is fixed since it was published. To get another type, add a new field and remove this one.</small>}
      </label>
      {is("select", "multi_select") && (
        <label className={styles.field}>
          Choices, one per line
          <textarea value={f.options} rows={4} required onChange={(event) => onChange({ options: event.target.value })} />
        </label>
      )}
      {is("currency") && text("currency", "Currency", { required: true, pattern: "[A-Za-z]{3}", maxLength: 3, title: "Three letters, such as EUR", placeholder: "EUR" })}
      {is("decimal", "currency") && text("decimals", "Decimal places", { type: "number", min: 0, max: 6, required: true })}
      <label className={styles.check}>
        <input type="checkbox" checked={f.required} onChange={(event) => onChange({ required: event.target.checked })} /> {is("checkbox") ? "Must be ticked" : "Required"}
      </label>
      {text("help", "Explanation (optional)", { maxLength: 300 })}
      {possible.length > 0 && (
        <label className={styles.field}>
          Show this field
          <select value={other?.uid ?? ""} onChange={(event) => onChange({ show_if: event.target.value ? { uid: Number(event.target.value), is: [] } : null })}>
            <option value="">Always</option>
            {possible.map((o) => <option key={o.uid} value={o.uid}>Depending on {o.label}</option>)}
          </select>
        </label>
      )}
      {other && f.show_if && (
        <fieldset className={styles.choices}>
          <legend>Only if {other.label} is</legend>
          {answers.map((a) => (
            <label key={a} className={styles.check}>
              <input
                type="checkbox"
                checked={f.show_if!.is.includes(a)}
                onChange={(event) => onChange({ show_if: { uid: other.uid, is: answers.filter((v) => (v === a ? event.target.checked : f.show_if!.is.includes(v))) } })}
              />{" "}
              {other.type === "checkbox" ? (a === "true" ? "Yes" : "No") : a}
            </label>
          ))}
        </fieldset>
      )}
      {is("number", "decimal", "currency", "date") && (
        <>
          {text("min", is("date") ? "Earliest day (optional)" : "Smallest value (optional)", limit)}
          {text("max", is("date") ? "Latest day (optional)" : "Largest value (optional)", limit)}
        </>
      )}
      {is("text", "textarea") && text("max_length", "Most characters (optional)", { type: "number", min: 1, max: is("text") ? 1000 : 5000 })}
      {is("text") && text("pattern", "Form, as a regular expression (optional)", { maxLength: 200, spellCheck: false, placeholder: "[A-Z]{2}[0-9]{6}" })}
      {hasDefault(f.type) && sample && (
        <FieldInputs fields={[{ ...sample, label: is("checkbox") ? "Ticked at first" : "Filled in at first", required: false, help: "" }]} inputs={{ [sample.key]: f.default }} onChange={(_, input) => onChange({ default: input })} {...places} />
      )}
    </div>
  );
}

/** The fields of a template to try out. Nothing is saved. */
export function FormPreview({ definition: { description, fields }, ...places }: Places & { definition: Definition }) {
  const [inputs, setInputs] = useState<Inputs>({});
  const named = fields.map((f) => ({ ...f, label: f.label || "New field" }));
  return (
    <div className={styles.form}>
      {description && <p>{description}</p>}
      {fields.length === 0 && <p className={styles.empty}>No fields.</p>}
      <FieldInputs fields={named} inputs={{ ...defaults(fields), ...inputs }} onChange={(key, input) => setInputs((all) => ({ ...all, [key]: input }))} {...places} />
    </div>
  );
}
