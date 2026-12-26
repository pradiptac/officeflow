import type { Metadata } from "next";
import Link from "next/link";
import { ApiForm } from "@/components/api-form";
import { Empty, Intro, Next } from "@/components/ui/text";
import { Item, ItemContent, ItemList } from "@/components/ui/item";
import { Section } from "@/components/ui/section";
import { FormField, Input } from "@/components/ui/field";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import type { Group, Page } from "@/lib/types";

export const metadata: Metadata = { title: "Groups" };

export default async function Groups({ searchParams }: { searchParams: Promise<{ cursor?: string | string[] }> }) {
  const query = new URLSearchParams({ cursor: String((await searchParams).cursor ?? "") });
  const [{ may }, { groups, next_cursor }] = await Promise.all([signedIn(), load<Page<"groups", Group>>(`/groups?${query}`)]);
  const manage = may("groups.manage");
  return (
    <>
      <h1>Groups</h1>
      <Intro>People from different departments who work together or need the same permissions.</Intro>

      <Section aria-label="All groups">
        {groups.length === 0 ? (
          <Empty>There are no groups yet.{manage && " Add the first one below."}</Empty>
        ) : (
          <ItemList>
            {groups.map((g) => (
              <Item key={g.id}>
                <ItemContent><Link href={`/groups/${g.id}`}>{g.name}</Link></ItemContent>
                <span>{g.members === 1 ? "1 member" : `${g.members} members`}</span>
              </Item>
            ))}
          </ItemList>
        )}
        {next_cursor && <Next href={`/groups?${new URLSearchParams({ cursor: next_cursor })}`}>Next page</Next>}
      </Section>

      {manage && (
        <Section title="Add a group">
          <ApiForm method="POST" path="/groups" submit="Add group" done="Group added." inline>
            <FormField>
              Name
              <Input name="name" required maxLength={200} autoComplete="off" />
            </FormField>
          </ApiForm>
        </Section>
      )}
    </>
  );
}
