import type { Metadata } from "next";
import Link from "next/link";
import { redirect } from "next/navigation";
import { ApiButton, ApiForm } from "@/components/api-form";
import { Fold } from "@/components/fold";
import { KeptDocuments } from "@/components/kept-documents";
import { RuleForm } from "@/components/rule-form";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import { dateFields, describePeriod, documentCount } from "@/lib/retention";
import { inTreeOrder } from "@/lib/tree";
import type { Department, Document, Page, RetentionRule, Template } from "@/lib/types";

export const metadata: Metadata = { title: "Retention rule" };

type Props = { params: Promise<{ id: string }>; searchParams: Promise<{ cursor?: string | string[] }> };

export default async function Rule({ params, searchParams }: Props) {
  const [{ may }, { id: raw }, { cursor: from = "" }] = await Promise.all([signedIn(), params, searchParams]);
  if (!may("retention.manage")) {
    redirect("/retention");
  }
  const [id, cursor] = [encodeURIComponent(raw), String(from)];
  const path = `/retention-policies/${id}`;
  const rule = await load<RetentionRule>(path); // first, so that a wrong address is just not found
  const [found, { templates }, { departments }] = await Promise.all([
    load<Page<"documents", Document>>(`/documents?${new URLSearchParams({ retention_policy: id, cursor })}`),
    load<{ templates: Template[] }>("/document-templates"),
    load<{ departments: Department[] }>("/departments"),
  ]);
  const { documents, departments: places, templates: kinds } = rule.usage!;
  const used = [...kinds.map((t) => ({ ...t, href: `/templates/${t.id}`, what: "Template" })), ...places.map((d) => ({ ...d, href: `/departments/${d.id}`, what: "Department" }))];
  return (
    <>
      <Link href="/retention" className={styles.back}>All rules</Link>
      <h1>{rule.name}</h1>
      <p className={styles.intro}>{describePeriod(rule)}.{!rule.active && " Switched off: no document gets this rule any more. Those that have it keep it."}</p>
      {rule.description && <p className={styles.text}>{rule.description}</p>}

      <section className={styles.section}>
        <h2>New documents</h2>
        {used.length === 0 ? (
          <p className={styles.empty}>No new document gets this rule by itself. You choose that on the page of a department{may("templates.manage") && " or in a template"}.</p>
        ) : (
          <>
            <p className={`${styles.intro} ${styles.before}`}>They get this rule from:</p>
            <ul className={styles.list}>
              {used.map((u) => <li key={u.id} className={styles.row}><span className={styles.what}><Link href={u.href}>{u.name}</Link><small>{u.what}</small></span></li>)}
            </ul>
          </>
        )}
      </section>

      <section className={styles.section}>
        <h2>{documents === 0 ? "Documents" : `${documentCount(documents)} with this rule`}</h2>
        <KeptDocuments page={`/retention/${id}`} found={found} total={documents} cursor={cursor} />
        {rule.active && (
          <Fold title="Give it to documents without a rule"><ApiForm method="POST" path={`${path}/documents`} submit="Give this rule" done="Done.">
            <label className={styles.field}>
              In which department
              <select name="department_id">
                <option value="">Everywhere</option>
                {inTreeOrder(departments).map((d) => <option key={d.id} value={d.id}>{d.path}, with those below it</option>)}
              </select>
            </label>
            {rule.period.starts !== "field" && templates.length > 0 && (
              <label className={styles.field}>
                Made with which template
                <select name="template_id">
                  <option value="">Any or none</option>
                  {templates.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
                </select>
              </label>
            )}
            <p>Also documents that you cannot see. A document that has another rule keeps it.</p>
          </ApiForm></Fold>
        )}
      </section>

      <section className={styles.section}>
        <h2>Change</h2>
        <p className={`${styles.intro} ${styles.before}`}>A change counts at once{documents > 0 && ` for ${documents === 1 ? "the document" : `all ${documents} documents`} with this rule`}.</p>
        <RuleForm rule={rule} templates={dateFields(templates)} />
        <div className={styles.actions}>
          <ApiButton
            method="PATCH"
            path={path}
            body={{ revision: rule.revision, active: !rule.active }}
            label={rule.active ? "Switch off" : "Switch on"}
            about={rule.name}
            question={rule.active ? `Switch off ${rule.name}?` : undefined}
            detail="No document gets this rule any more. Documents that have it keep it."
          />
        </div>
      </section>
    </>
  );
}
