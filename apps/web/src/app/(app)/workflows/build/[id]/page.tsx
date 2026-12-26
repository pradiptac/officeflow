import type { Metadata } from "next";
import { notFound, redirect } from "next/navigation";
import { ApiButton } from "@/components/api-form";
import { LocalDate } from "@/components/local-date";
import { PublishedVersions } from "@/components/published-versions";
import styles from "@/components/ui.module.css";
import { Actions, Back, Intro, prose } from "@/components/ui/text";
import { Section } from "@/components/ui/section";
import { WorkflowEditor } from "@/components/workflow-editor";
import { WorkflowPlan } from "@/components/workflow-plan";
import { load, tryLoad } from "@/lib/api";
import { signedIn } from "@/lib/me";
import { loadPlaces } from "@/lib/places";
import type { Template, Workflow, WorkflowDefinition } from "@/lib/types";
import { cn } from "@/lib/cn";

export const metadata: Metadata = { title: "Build a workflow" };

type Props = { params: Promise<{ id: string }>; searchParams: Promise<{ version?: string | string[] }> };

export default async function BuildWorkflow({ params, searchParams }: Props) {
  const id = encodeURIComponent((await params).id);
  if (!(await signedIn()).may("workflows.manage")) {
    redirect("/workflows");
  }
  const [workflow, places, { templates }] = await Promise.all([
    load<Workflow>(`/workflow-templates/${id}`),
    loadPlaces(),
    load<{ templates: Template[] }>("/document-templates"),
  ]);
  const versions = workflow.versions ?? [];
  const wanted = (await searchParams).version;
  const version = versions.find((v) => String(v.number) === wanted);
  if (wanted !== undefined && !version) {
    notFound();
  }
  const definition = version && (await load<WorkflowDefinition>(`/workflow-templates/${id}/versions/${version.number}`));

  // A template that is switched off is not in the list, but may still be in use here.
  const used = [(definition ?? workflow.draft ?? workflow.definition)?.template_id].filter((t) => t && !templates.some((other) => other.id === t));
  const more = await Promise.all(used.map((t) => tryLoad<Template>(`/document-templates/${t}`)));
  const kinds = [...templates, ...more.filter((t) => t !== null)].map(({ id, name, definition }) => ({ id, name, fields: definition?.fields ?? [] }));

  if (definition) {
    const kind = kinds.find((k) => k.id === definition.template_id);
    const names = {
      people: workflow.names ?? {},
      groups: Object.fromEntries(places.groups.map((g) => [g.id, g.name])),
      departments: Object.fromEntries(places.departments.map((d) => [d.id, d.path])),
      fields: kind?.fields ?? [],
    };
    return (
      <>
        <Back href={`/workflows/build/${id}`}>Change {workflow.name}</Back>
        <h1>{workflow.name}, version {version.number}</h1>
        <Intro>Published by {version.published_by}, <LocalDate value={version.published_at} />. {kind ? `For documents with the template ${kind.name}.` : "For all documents."}{definition.archive && " It puts the document into the archive when it is approved or completed."}</Intro>
        {definition.description && <p className={prose}>{definition.description}</p>}
        <div className={cn(styles.drawing, "mt-6")}><WorkflowPlan steps={definition.steps} names={names} /></div>
      </>
    );
  }
  return (
    <>
      <Back href="/workflows/build">All workflows to build</Back>
      <h1>{workflow.name}</h1>
      <WorkflowEditor key={id} workflow={workflow} kinds={kinds} {...places} />
      {versions.length > 0 ? (
        <PublishedVersions path={`/workflows/build/${id}`} versions={versions} current={workflow.version} />
      ) : (
        <Section title="Delete">
          <Intro>Only possible until it is published. Later you can switch it off.</Intro>
          <Actions>
            <ApiButton method="DELETE" path={`/workflow-templates/${id}`} label="Delete workflow" about={workflow.name} question={`Delete ${workflow.name}?`} goTo="/workflows/build" />
          </Actions>
        </Section>
      )}
    </>
  );
}
