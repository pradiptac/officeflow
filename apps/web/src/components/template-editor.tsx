"use client";

import { useRef, useState } from "react";
import { defaults, typeNames, type Inputs } from "@/lib/fields";
import { lines } from "@/lib/form";
import { hasDefault, newField, toDefinition, toDraft, type Draft, type Editing } from "@/lib/template";
import type { Definition, FieldType, Named, Template } from "@/lib/types";
import { DraftActions, DraftStatus, reportAll, useDraft } from "./draft-editor";
import { FieldInputs, type Places } from "./field-inputs";
import { TagField } from "./tag-field";
import styles from "./ui.module.css";
import { Check, Checkbox, FieldSet, FormField, Hint, Input, Select, Textarea, stacked } from "./ui/field";
import { Actions } from "./ui/text";
import { Button } from "./ui/button";

const empty: Definition = { description: "", classification: "internal", tags: [], workflow: null, retention: null, fields: [] };

const start = (t: Template) => ({ name: t.name, code: t.code ?? "", draft: toDraft(t.draft ?? t.definition ?? empty, t.suggested_tags ?? []) });

/**
 * Changes a template. The name, the code and whether it is offered count at once; the rest
 * is a draft until it is published.
 */
export function TemplateEditor({ template: loaded, workflows, rules, ...places }: Places & { template: Template; workflows: Named[]; rules: Named[] }) {
  const path = `/document-templates/${loaded.id}`;
  const editor = useDraft(loaded, path, start);
  const { item: template, form, edit } = editor;
  const [opened, setOpened] = useState(0); // the field that was just added
  const uid = useRef(1000);
  const element = useRef<HTMLFormElement>(null);
  const { draft } = form;
  const keys = template.keys ?? {};

  const editDraft = (change: Partial<Draft>) => edit((all) => ({ draft: { ...all.draft, ...change } }));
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

  const save = (revision: number): [string, string, object] => ["PATCH", path, { revision, name: form.name, code: form.code.trim().toUpperCase() || null, draft: toDefinition(draft, keys) }];

  function onSubmit(event: React.SyntheticEvent<HTMLFormElement>) {
    event.preventDefault();
    void editor.run("Draft saved.", save);
  }

  return (
    <>
      <DraftStatus editor={editor} />
      <div className={styles.sheets}>
        <form ref={element} onSubmit={onSubmit} className={stacked} onInvalidCapture={(event) => (event.target as Element).closest("details")?.setAttribute("open", "")}>
          <FormField>
            Name
            <Input value={form.name} onChange={(event) => edit(() => ({ name: event.target.value }))} required maxLength={200} autoComplete="off" />
          </FormField>
          <FormField>
            Code in document numbers (optional)
            <Input value={form.code} onChange={(event) => edit(() => ({ code: event.target.value }))} maxLength={10} pattern="[A-Za-z0-9]+" title="Letters and digits" autoComplete="off" />
            <Hint as="small">Used where the format in the settings says {"{template}"}. Name and code count as soon as you save.</Hint>
          </FormField>
          <FormField>
            Description (optional)
            <Textarea value={draft.description} onChange={(event) => editDraft({ description: event.target.value })} rows={2} maxLength={1000} />
          </FormField>
          <FormField>
            Who can see new documents at first
            <Select value={draft.classification} onChange={(event) => editDraft({ classification: event.target.value as Definition["classification"] })}>
              <option value="internal">Everyone in the department</option>
              <option value="confidential">Confidential: only owner, managers and people with a role</option>
            </Select>
          </FormField>
          <TagField label="Suggested tags" tags={draft.tags} onChange={(tags) => editDraft({ tags })} />
          {(workflows.length > 0 || draft.workflow) && (
            <FormField>
              Suggested workflow
              <Select value={draft.workflow} onChange={(event) => editDraft({ workflow: event.target.value })}>
                <option value="">None</option>
                {draft.workflow && !workflows.some((w) => w.id === draft.workflow) && <option value={draft.workflow}>One that is switched off</option>}
                {workflows.map((w) => <option key={w.id} value={w.id}>{w.name}</option>)}
              </Select>
              <Hint as="small">It is already chosen when somebody starts a workflow for a document with this template. It does not start by itself.</Hint>
            </FormField>
          )}
          {(rules.length > 0 || draft.retention) && (
            <FormField>
              Retention rule
              <Select value={draft.retention} onChange={(event) => editDraft({ retention: event.target.value })}>
                <option value="">The one of the department</option>
                {draft.retention && !rules.some((r) => r.id === draft.retention) && <option value={draft.retention}>One that is switched off</option>}
                {rules.map((r) => <option key={r.id} value={r.id}>{r.name}</option>)}
              </Select>
              <Hint as="small">It says how long new documents are kept.</Hint>
            </FormField>
          )}

          <h2 className="mt-6 mb-3 text-sm">Fields</h2>
          {draft.fields.length === 0 && <p>No fields yet. Without fields a template only gives new documents a code, tags and a visibility.</p>}
          {draft.fields.length > 0 && <ol className={styles.fields}>
            {draft.fields.map((f, i) => (
              <li key={f.uid}>
                <details open={f.uid === opened || undefined}>
                  <summary>
                    <span>{f.label || "New field"}</span>
                    <small>{typeNames[f.type]}{f.required && ", required"}{f.show_if && ", not always shown"}</small>
                  </summary>
                  <FieldSettings field={f} earlier={draft.fields.slice(0, i)} fixedType={f.key !== undefined && f.key in keys} focus={f.uid === opened} places={places} onChange={(change) => editField(f.uid, change)} />
                  <Actions>
                    {i > 0 && <Button type="button" variant="outline" aria-label={`Move ${f.label} up`} onClick={() => move(f.uid, -1)}>Move up</Button>}
                    {i < draft.fields.length - 1 && <Button type="button" variant="outline" aria-label={`Move ${f.label} down`} onClick={() => move(f.uid, 1)}>Move down</Button>}
                    <Button type="button" variant="outline" aria-label={`Remove ${f.label || "this field"}`} onClick={() => remove(f.uid)}>Remove</Button>
                  </Actions>
                </details>
              </li>
            ))}
          </ol>}
          <Button type="button" variant="outline" onClick={add}>Add a field</Button>

          <DraftActions
            editor={editor}
            save={save}
            check={() => reportAll(element)}
            effect="New documents use it from now on. Documents that exist already keep their version."
            off="Switched off. Nobody can choose it for new documents."
          />
        </form>
        <section aria-labelledby="preview" className={styles.preview}>
          <h2 id="preview">What people fill in</h2>
          <FormPreview key={template.revision} definition={toDefinition(draft, keys)} {...places} />
        </section>
      </div>
    </>
  );
}

type SettingsProps = { field: Editing; earlier: Editing[]; fixedType: boolean; focus: boolean; places: Places; onChange: (change: Partial<Editing>) => void };

function FieldSettings({ field: f, earlier, fixedType, focus, places, onChange }: SettingsProps) {
  const text = (key: "label" | "help" | "max_length" | "pattern" | "min" | "max" | "decimals" | "currency", label: string, more: React.InputHTMLAttributes<HTMLInputElement> = {}) => (
    <FormField>{label}<Input value={f[key]} autoComplete="off" onChange={(event) => onChange({ [key]: event.target.value })} {...more} /></FormField>
  );
  const is = (...types: FieldType[]) => types.includes(f.type);
  const limit = is("date") ? { type: "date" } : { type: "number", step: is("number") ? 1 : "any" };
  const possible = earlier.filter((other) => ["select", "multi_select", "checkbox"].includes(other.type));
  const other = possible.find((o) => o.uid === f.show_if?.uid);
  const answers = other?.type === "checkbox" ? ["true", "false"] : lines(other?.options ?? "");
  // A default is entered with the field itself. It must not be required there.
  const [sample] = toDefinition({ description: "", classification: "internal", tags: [], workflow: "", retention: "", fields: [{ ...f, show_if: null }] }, {}).fields;
  return (
    <div className={stacked}>
      {text("label", "Name of the field", { required: true, maxLength: 100, autoFocus: focus })}
      <FormField>
        Type
        <Select value={f.type} disabled={fixedType} onChange={(event) => onChange({ type: event.target.value as FieldType, default: "", min: "", max: "" })}>
          {Object.entries(typeNames).map(([type, name]) => <option key={type} value={type}>{name}</option>)}
        </Select>
        {fixedType && <Hint as="small">The type is fixed since it was published. To get another type, add a new field and remove this one.</Hint>}
      </FormField>
      {is("select", "multi_select") && (
        <FormField>
          Choices, one per line
          <Textarea value={f.options} rows={4} required onChange={(event) => onChange({ options: event.target.value })} />
        </FormField>
      )}
      {is("currency") && text("currency", "Currency", { required: true, pattern: "[A-Za-z]{3}", maxLength: 3, title: "Three letters, such as EUR", placeholder: "EUR" })}
      {is("decimal", "currency") && text("decimals", "Decimal places", { type: "number", min: 0, max: 6, required: true })}
      <Check>
        <Checkbox checked={f.required} onChange={(event) => onChange({ required: event.target.checked })} /> {is("checkbox") ? "Must be ticked" : "Required"}
      </Check>
      {text("help", "Explanation (optional)", { maxLength: 300 })}
      {possible.length > 0 && (
        <FormField>
          Show this field
          <Select value={other?.uid ?? ""} onChange={(event) => onChange({ show_if: event.target.value ? { uid: Number(event.target.value), is: [] } : null })}>
            <option value="">Always</option>
            {possible.map((o) => <option key={o.uid} value={o.uid}>Depending on {o.label}</option>)}
          </Select>
        </FormField>
      )}
      {other && f.show_if && (
        <FieldSet>
          <legend>Only if {other.label} is</legend>
          {answers.map((a) => (
            <Check key={a}>
              <Checkbox
                checked={f.show_if!.is.includes(a)}
                onChange={(event) => onChange({ show_if: { uid: other.uid, is: answers.filter((v) => (v === a ? event.target.checked : f.show_if!.is.includes(v))) } })}
              />{" "}
              {other.type === "checkbox" ? (a === "true" ? "Yes" : "No") : a}
            </Check>
          ))}
        </FieldSet>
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
    <div className={stacked}>
      {description && <p>{description}</p>}
      {fields.length === 0 && <Hint>No fields.</Hint>}
      <FieldInputs fields={named} inputs={{ ...defaults(fields), ...inputs }} onChange={(key, input) => setInputs((all) => ({ ...all, [key]: input }))} {...places} />
    </div>
  );
}
