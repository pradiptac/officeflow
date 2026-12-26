import type { Metadata } from "next";
import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { ApiButton } from "@/components/api-form";
import { LocalDate } from "@/components/local-date";
import { PublishedVersions } from "@/components/published-versions";
import { FormPreview, TemplateEditor } from "@/components/template-editor";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import { loadPlaces } from "@/lib/places";
import { rulesFor } from "@/lib/retention";
import { usableFor } from "@/lib/workflow";
import type { Definition, RetentionRule, Template, Workflow } from "@/lib/types";

export const metadata: Metadata = { title: "Template" };

type Props = { params: Promise<{ id: string }>; searchParams: Promise<{ version?: string | string[] }> };

export default async function TemplatePage({ params, searchParams }: Props) {
  const id = encodeURIComponent((await params).id);
  if (!(await signedIn()).may("templates.manage")) {
    redirect("/templates");
  }
  const [template, places, { workflows }, { policies }] = await Promise.all([
    load<Template>(`/document-templates/${id}`),
    loadPlaces(),
    load<{ workflows: Workflow[] }>("/workflow-templates"),
    load<{ policies: RetentionRule[] }>("/retention-policies"),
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
      <TemplateEditor key={id} template={template} workflows={usableFor(workflows, id)} rules={rulesFor(policies, id)} {...places} />
      {versions.length > 0 ? (
        <PublishedVersions path={`/templates/${id}`} versions={versions} current={template.version} />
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
