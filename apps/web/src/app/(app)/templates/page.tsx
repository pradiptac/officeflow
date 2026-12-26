import type { Metadata } from "next";
import Link from "next/link";
import { ApiForm } from "@/components/api-form";
import { Empty, Intro } from "@/components/ui/text";
import { Item, ItemContent, ItemList } from "@/components/ui/item";
import { Badge } from "@/components/ui/badge";
import { Section } from "@/components/ui/section";
import { FormField, Input } from "@/components/ui/field";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import type { Template } from "@/lib/types";

export const metadata: Metadata = { title: "Templates" };

export default async function Templates() {
  if (!(await signedIn()).may("templates.manage")) {
    return (
      <>
        <h1>Templates</h1>
        <Intro>You do not have permission to change templates. You can still choose one when you upload a document.</Intro>
      </>
    );
  }
  const { templates } = await load<{ templates: Template[] }>("/document-templates?all=true");
  return (
    <>
      <h1>Templates</h1>
      <Intro>A template says what to fill in for one kind of document, such as an invoice or a contract. People choose it when they upload.</Intro>
      {templates.length === 0 ? (
        <Empty className="mt-6">There are no templates yet. Add the first one below.</Empty>
      ) : (
        <ItemList className="mt-6">
          {templates.map((t) => (
            <Item key={t.id}>
              <ItemContent>
                <Link href={`/templates/${t.id}`}>{t.name}</Link>
                <small>{t.definition ? `Version ${t.version}, ${count(t.definition.fields.length)}` : "Not published yet"}{t.code && `, code ${t.code}`}</small>
              </ItemContent>
              {t.version !== null && t.has_draft && <Badge tone="info">Unpublished changes</Badge>}
              {!t.active && <Badge tone="bad">Switched off</Badge>}
            </Item>
          ))}
        </ItemList>
      )}
      <Section title="Add a template">
        <ApiForm method="POST" path="/document-templates" submit="Add template" done="Template added. Open it to add fields and to publish it.">
          <FormField>
            Name
            <Input name="name" required maxLength={200} autoComplete="off" placeholder="Invoice" />
          </FormField>
          <FormField>
            Code in document numbers (optional)
            <Input name="code" maxLength={10} pattern="[A-Z0-9]+" title="Capital letters and digits" autoComplete="off" placeholder="INV" />
          </FormField>
        </ApiForm>
      </Section>
    </>
  );
}

const count = (fields: number) => (fields === 1 ? "1 field" : `${fields} fields`);
