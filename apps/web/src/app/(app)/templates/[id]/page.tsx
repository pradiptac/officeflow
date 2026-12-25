import type { Metadata } from "next";
import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { ApiButton } from "@/components/api-form";
import { LocalDate } from "@/components/local-date";
import { FormPreview, TemplateEditor } from "@/components/template-editor";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import { loadPlaces } from "@/lib/places";
import { usableFor } from "@/lib/workflow";
import type { Definition, Template, Workflow } from "@/lib/types";

export const metadata: Metadata = { title: "Template" };

type Props = { params: Promise<{ id: string }>; searchParams: Promise<{ version?: string | string[] }> };

export default async function TemplatePage({ params, searchParams }: Props) {
  const id = encodeURIComponent((await params).id);
  if (!(await signedIn()).may("templates.manage")) {
    redirect("/templates");
  }
  const [template, places, { workflows }] = await Promise.all([
    load<Template>(`/document-templates/${id}`),
    loadPlaces(),
    load<{ workflows: Workflow[] }>("/workflow-templates"),
  ]);
  const versions = template.versions ?? [];
  const wanted = (await searchParams).version;
  if (wanted !== undefined) {
    const version = versions.find((v) => String(v.number) === wanted);
    if (!version) {
      notFound();
    }
    const definition = await load<Definition>(`/document-templates/${id}/versions/${version.number}`);
    return (
      <>
        <Link href={`/templates/${id}`} className={styles.back}>Change {template.name}</Link>
        <h1>{template.name}, version {version.number}</h1>
        <p className={styles.intro}>Published by {version.published_by}, <LocalDate value={version.published_at} />. This is what people filled in with it.</p>
        <div className={styles.section}><FormPreview definition={definition} {...places} /></div>
      </>
    );
  }
  return (
    <>
      <Link href="/templates" className={styles.back}>All templates</Link>
      <h1>{template.name}</h1>
      <TemplateEditor key={id} template={template} workflows={usableFor(workflows, id)} {...places} />
      {versions.length > 0 ? (
        <section className={styles.section}>
          <h2>Published versions</h2>
          <ul className={styles.list}>
            {versions.map((v) => (
              <li key={v.number} className={styles.row}>
                <span className={styles.what}>
                  <Link href={`/templates/${id}?version=${v.number}`}>Version {v.number}</Link>
                  <small>{v.published_by}, <LocalDate value={v.published_at} /></small>
                </span>
                {v.number === template.version && <span className={styles.mark}>In use</span>}
              </li>
            ))}
          </ul>
        </section>
      ) : (
        <section className={styles.section}>
          <h2>Delete</h2>
          <p className={styles.intro}>Only possible until it is published. Later you can switch it off.</p>
          <div className={styles.actions}>
            <ApiButton method="DELETE" path={`/document-templates/${id}`} label="Delete template" about={template.name} question={`Delete ${template.name}?`} goTo="/templates" />
          </div>
        </section>
      )}
    </>
  );
}
