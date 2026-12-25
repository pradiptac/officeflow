"use client";

import { useState } from "react";
import { carry, defaults, toInputs, toValues } from "@/lib/fields";
import type { Document, Field, Named, Template } from "@/lib/types";
import { ApiForm } from "./api-form";
import { FieldInputs, type Places } from "./field-inputs";
import { TagField } from "./tag-field";
import styles from "./ui.module.css";

type Props = Places & { document: Pick<Document, "id" | "revision" | "template" | "fields" | "references">; templates: Pick<Template, "id" | "name" | "version" | "definition">[] };

/**
 * Changes the template and the fields of a document. The document keeps the version of its
 * template until somebody chooses another one.
 */
export function DocumentFields({ document, templates, ...places }: Props) {
  const { template, revision } = document;
  const kinds = new Map<string, { name: string; fields: Field[] }>([["", { name: "None", fields: [] }]]);
  if (template) {
    kinds.set(`${template.id} ${template.version}`, { name: template.version < template.latest ? `${template.name}, version ${template.version} (no change)` : template.name, fields: template.fields ?? [] });
  }
  for (const t of templates) {
    const key = `${t.id} ${t.version}`;
    if (!kinds.has(key)) {
      kinds.set(key, { name: t.id === template?.id ? `${t.name}, newest version` : t.name, fields: t.definition?.fields ?? [] });
    }
  }
  const saved = template ? `${template.id} ${template.version}` : "";
  const [chosen, setChosen] = useState(saved);
  const [inputs, setInputs] = useState(() => toInputs(document.fields ?? {}));
  const current = kinds.has(chosen) ? chosen : saved; // somebody has published another version meanwhile
  const fields = kinds.get(current)!.fields;

  function choose(next: string) {
    const other = kinds.get(next)!.fields;
    setInputs(next === saved ? toInputs(document.fields ?? {}) : fields.length > 0 ? carry(fields, other, inputs) : defaults(other));
    setChosen(next);
  }

  const template_id = current === "" ? null : current.split(" ")[0];
  const body = { revision, ...(current !== saved && { template_id }), ...(current !== "" && { fields: toValues(fields, inputs) }) };
  return (
    <ApiForm method="PATCH" path={`/documents/${document.id}`} fixed={body} submit="Save fields" done="Saved." keep>
      <label className={styles.field}>
        Template
        <select value={current} onChange={(event) => choose(event.target.value)}>
          {[...kinds].map(([key, { name }]) => <option key={key} value={key}>{name}</option>)}
        </select>
      </label>
      {current !== saved && saved !== "" && <p>Fields that are not in the new template are removed from the document when you save. The number stays the same.</p>}
      <FieldInputs key={current} fields={fields} inputs={inputs} references={document.references} onChange={(key, input) => setInputs((all) => ({ ...all, [key]: input }))} {...places} />
    </ApiForm>
  );
}

export function DocumentTags({ document }: { document: Pick<Document, "id" | "revision" | "title" | "tags" | "template" | "department"> }) {
  const [tags, setTags] = useState<Named[]>(document.tags);
  return (
    <ApiForm method="PATCH" path={`/documents/${document.id}`} fixed={{ revision: document.revision, tags: tags.map((t) => t.id) }} submit="Save tags" done="Saved." keep>
      <TagField tags={tags} onChange={setTags} department={document.department?.id} template={document.template?.id} text={document.title} />
    </ApiForm>
  );
}
