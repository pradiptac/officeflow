import type { Metadata } from "next";
import Link from "next/link";
import { redirect } from "next/navigation";
import { ApiButton, ApiForm } from "@/components/api-form";
import { Fold } from "@/components/ui/fold";
import { KeptDocuments } from "@/components/kept-documents";
import { RuleForm } from "@/components/rule-form";
import { Actions, Back, Empty, Intro, prose } from "@/components/ui/text";
import { Section } from "@/components/ui/section";
import { Item, ItemContent, ItemList } from "@/components/ui/item";
import { FormField, Select } from "@/components/ui/field";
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
      <Back href="/retention">All rules</Back>
      <h1>{rule.name}</h1>
      <Intro>{describePeriod(rule)}.{!rule.active && " Switched off: no document gets this rule any more. Those that have it keep it."}</Intro>
      {rule.description && <p className={prose}>{rule.description}</p>}

      <Section title="New documents">
        {used.length === 0 ? (
          <Empty>No new document gets this rule by itself. You choose that on the page of a department{may("templates.manage") && " or in a template"}.</Empty>
        ) : (
          <>
            <Intro className="mb-4">They get this rule from:</Intro>
            <ItemList>
              {used.map((u) => <Item key={u.id}><ItemContent><Link href={u.href}>{u.name}</Link><small>{u.what}</small></ItemContent></Item>)}
            </ItemList>
          </>
        )}
      </Section>

      <Section title={documents === 0 ? "Documents" : `${documentCount(documents)} with this rule`}>
        <KeptDocuments page={`/retention/${id}`} found={found} total={documents} cursor={cursor} />
        {rule.active && (
          <Fold title="Give it to documents without a rule"><ApiForm method="POST" path={`${path}/documents`} submit="Give this rule" done="Done.">
            <FormField>
              In which department
              <Select name="department_id">
                <option value="">Everywhere</option>
                {inTreeOrder(departments).map((d) => <option key={d.id} value={d.id}>{d.path}, with those below it</option>)}
              </Select>
            </FormField>
            {rule.period.starts !== "field" && templates.length > 0 && (
              <FormField>
                Made with which template
                <Select name="template_id">
                  <option value="">Any or none</option>
                  {templates.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
                </Select>
              </FormField>
            )}
            <p>Also documents that you cannot see. A document that has another rule keeps it.</p>
          </ApiForm></Fold>
        )}
      </Section>

      <Section title="Change">
        <Intro className="mb-4">A change counts at once{documents > 0 && ` for ${documents === 1 ? "the document" : `all ${documents} documents`} with this rule`}.</Intro>
        <RuleForm rule={rule} templates={dateFields(templates)} />
        <Actions>
          <ApiButton
            method="PATCH"
            path={path}
            body={{ revision: rule.revision, active: !rule.active }}
            label={rule.active ? "Switch off" : "Switch on"}
            about={rule.name}
            question={rule.active ? `Switch off ${rule.name}?` : undefined}
            detail="No document gets this rule any more. Documents that have it keep it."
          />
        </Actions>
      </Section>
    </>
  );
}
