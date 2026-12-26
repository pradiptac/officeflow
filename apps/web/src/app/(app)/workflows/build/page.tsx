import type { Metadata } from "next";
import Link from "next/link";
import { redirect } from "next/navigation";
import { ApiForm } from "@/components/api-form";
import { Back, Empty, Intro } from "@/components/ui/text";
import { Item, ItemContent, ItemList } from "@/components/ui/item";
import { Badge } from "@/components/ui/badge";
import { Section } from "@/components/ui/section";
import { FormField, Input } from "@/components/ui/field";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import type { Step, Workflow } from "@/lib/types";

export const metadata: Metadata = { title: "Build workflows" };

export default async function BuildWorkflows() {
  if (!(await signedIn()).may("workflows.manage")) {
    redirect("/workflows");
  }
  const { workflows } = await load<{ workflows: Workflow[] }>("/workflow-templates?all=true");
  return (
    <>
      <Back href="/workflows">Workflows that were started</Back>
      <h1>Build workflows</h1>
      <Intro>A workflow says who has to check or approve a document, and in which order. People start it on the page of a document.</Intro>
      {workflows.length === 0 ? (
        <Empty className="mt-6">There are no workflows yet. Add the first one below.</Empty>
      ) : (
        <ItemList className="mt-6">
          {workflows.map((w) => (
            <Item key={w.id}>
              <ItemContent>
                <Link href={`/workflows/build/${w.id}`}>{w.name}</Link>
                <small>{w.definition ? `Version ${w.version}, ${steps(w.definition.steps)}` : "Not published yet"}</small>
              </ItemContent>
              {w.version !== null && w.has_draft && <Badge tone="info">Unpublished changes</Badge>}
              {!w.active && <Badge tone="bad">Switched off</Badge>}
            </Item>
          ))}
        </ItemList>
      )}
      <Section title="Add a workflow">
        <ApiForm method="POST" path="/workflow-templates" submit="Add workflow" done="Workflow added. Open it to add steps and to publish it.">
          <FormField>
            Name
            <Input name="name" required maxLength={200} autoComplete="off" placeholder="Release of contracts" />
          </FormField>
        </ApiForm>
      </Section>
    </>
  );
}

const count = (list: Step[]): number => list.reduce((n, s) => n + 1 + (s.branches ?? []).reduce((m, b) => m + count(b.steps), 0), 0);
const steps = (list: Step[]) => (count(list) === 1 ? "1 step" : `${count(list)} steps`);
