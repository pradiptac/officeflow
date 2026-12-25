import type { Metadata } from "next";
import Link from "next/link";
import { ApiForm } from "@/components/api-form";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import type { Template } from "@/lib/types";

export const metadata: Metadata = { title: "Templates" };

export default async function Templates() {
  if (!(await signedIn()).may("templates.manage")) {
    return (
      <>
        <h1>Templates</h1>
        <p className={styles.intro}>You do not have permission to change templates. You can still choose one when you upload a document.</p>
      </>
    );
  }
  const { templates } = await load<{ templates: Template[] }>("/document-templates?all=true");
  return (
    <>
      <h1>Templates</h1>
      <p className={styles.intro}>A template says what to fill in for one kind of document, such as an invoice or a contract. People choose it when they upload.</p>
      {templates.length === 0 ? (
        <p className={`${styles.empty} ${styles.section}`}>There are no templates yet. Add the first one below.</p>
      ) : (
        <ul className={`${styles.list} ${styles.section}`}>
          {templates.map((t) => (
            <li key={t.id} className={styles.row}>
              <span className={styles.what}>
                <Link href={`/templates/${t.id}`}>{t.name}</Link>
                <small>{t.definition ? `Version ${t.version}, ${count(t.definition.fields.length)}` : "Not published yet"}{t.code && `, code ${t.code}`}</small>
              </span>
              {t.version !== null && t.has_draft && <span className={styles.mark}>Unpublished changes</span>}
              {!t.active && <span className={styles.mark} data-tone="bad">Switched off</span>}
            </li>
          ))}
        </ul>
      )}
      <section className={styles.section}>
        <h2>Add a template</h2>
        <ApiForm method="POST" path="/document-templates" submit="Add template" done="Template added. Open it to add fields and to publish it.">
          <label className={styles.field}>
            Name
            <input name="name" required maxLength={200} autoComplete="off" placeholder="Invoice" />
          </label>
          <label className={styles.field}>
            Code in document numbers (optional)
            <input name="code" maxLength={10} pattern="[A-Z0-9]+" title="Capital letters and digits" autoComplete="off" placeholder="INV" />
          </label>
        </ApiForm>
      </section>
    </>
  );
}

const count = (fields: number) => (fields === 1 ? "1 field" : `${fields} fields`);
