import type { Metadata } from "next";
import Link from "next/link";
import { ApiForm } from "@/components/api-form";
import { TagWords } from "@/components/tag-words";
import { Empty, Intro, Next } from "@/components/ui/text";
import { Check, Checkbox, FormField, Input, Select, inline } from "@/components/ui/field";
import { Button } from "@/components/ui/button";
import { Item, ItemAside, ItemContent, ItemList } from "@/components/ui/item";
import { Badge } from "@/components/ui/badge";
import { Section } from "@/components/ui/section";
import { load } from "@/lib/api";
import { listPath } from "@/lib/documents";
import { signedIn } from "@/lib/me";
import { inTreeOrder } from "@/lib/tree";
import type { Department, Page, Tag } from "@/lib/types";

export const metadata: Metadata = { title: "Tags" };

type Tags = Page<"tags", Tag> & { can_create: { everywhere: boolean; departments: string[] } };

export default async function TagsPage({ searchParams }: { searchParams: Promise<Partial<Record<"q" | "cursor", string | string[]>>> }) {
  const params = await searchParams;
  const [q, cursor] = [String(params.q ?? "").trim(), String(params.cursor ?? "")];
  await signedIn();
  const [{ tags, next_cursor, can_create }, { departments }] = await Promise.all([
    load<Tags>(`/tags?${new URLSearchParams({ q, cursor })}`),
    load<{ departments: Department[] }>("/departments"),
  ]);
  const places = inTreeOrder(departments).filter((d) => can_create.departments.includes(d.id));
  return (
    <>
      <h1>Tags</h1>
      <Intro>The words that everybody here uses to describe documents. All of them are visible to everyone in the organization.</Intro>
      <div className="mt-6">
        <form className={inline} role="search">
          <FormField>
            Tag or another word for it
            <Input key={q} type="search" name="q" defaultValue={q} />
          </FormField>
          <Button variant="outline">Search</Button>
        </form>
        {tags.length === 0 ? (
          <Empty>{q ? <>No tag matches “{q}”. <Link href="/tags">Show all tags</Link></> : "There are no tags yet."}</Empty>
        ) : (
          <ItemList className="mt-3">
            {tags.map((t) => (
              <Item key={t.id}>
                <ItemContent>
                  {t.can_manage ? <Link href={`/tags/${t.id}`}>{t.name}</Link> : t.name}
                  {t.synonyms.length > 0 && <small>Also: {t.synonyms.join(", ")}</small>}
                </ItemContent>
                {t.restricted && <Badge>Restricted</Badge>}
                {!t.active && <Badge tone="bad">Switched off</Badge>}
                <ItemAside>{t.department ? `Only ${t.department.name}` : "All departments"}</ItemAside>
                <Link href={listPath({ tag: t.id })} aria-label={`Documents with the tag ${t.name}`}>{t.documents === null ? "Documents" : t.documents === 1 ? "1 document" : `${t.documents} documents`}</Link>
              </Item>
            ))}
          </ItemList>
        )}
        {next_cursor && <Next href={`/tags?${new URLSearchParams({ q, cursor: next_cursor })}`}>Next page</Next>}
      </div>
      {(can_create.everywhere || places.length > 0) && (
        <Section title="Add a tag">
          <ApiForm method="POST" path="/tags" submit="Add tag" done="Tag added.">
            <TagWords />
            <FormField>
              For documents of
              <Select name="department_id">
                {can_create.everywhere && <option value="">All departments</option>}
                {places.map((d) => <option key={d.id} value={d.id}>{d.path} and below</option>)}
              </Select>
            </FormField>
            <Check>
              <Checkbox name="restricted" /> Restricted: only people who manage this tag can add and remove it
            </Check>
          </ApiForm>
        </Section>
      )}
    </>
  );
}
