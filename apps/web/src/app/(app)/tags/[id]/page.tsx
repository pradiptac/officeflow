import type { Metadata } from "next";
import Link from "next/link";
import { redirect } from "next/navigation";
import { ApiButton, ApiForm } from "@/components/api-form";
import { MergeField } from "@/components/merge-field";
import { TagWords } from "@/components/tag-words";
import { Actions, Back, Intro } from "@/components/ui/text";
import { Section } from "@/components/ui/section";
import { Check, Checkbox } from "@/components/ui/field";
import { load } from "@/lib/api";
import { listPath } from "@/lib/documents";
import { signedIn } from "@/lib/me";
import type { Tag } from "@/lib/types";

export const metadata: Metadata = { title: "Tag" };

export default async function TagPage({ params }: { params: Promise<{ id: string }> }) {
  await signedIn();
  const path = `/tags/${encodeURIComponent((await params).id)}`;
  const tag = await load<Tag>(path);
  if (!tag.can_manage) {
    redirect("/tags");
  }
  const used = tag.documents === 1 ? "1 document has it" : `${tag.documents} documents have it`;
  return (
    <>
      <Back href="/tags">All tags</Back>
      <h1>{tag.name}</h1>
      <Intro>
        For documents of {tag.department ? `${tag.department.name} and the departments below it` : "all departments"}. <Link href={listPath({ tag: tag.id })}>{used}</Link>, not counting the trash.
      </Intro>

      <Section title="Change">
        <ApiForm method="PATCH" path={path} submit="Save tag" done="Saved." keep>
          <TagWords tag={tag} />
          <Check>
            <Checkbox name="restricted" defaultChecked={tag.restricted} /> Restricted: only people who manage this tag can add and remove it
          </Check>
          <Check>
            <Checkbox name="active" defaultChecked={tag.active} /> Can be added to documents. Otherwise it only stays where it is
          </Check>
        </ApiForm>
      </Section>

      <Section title="Merge into another tag">
        <Intro>All documents get the other tag instead, and “{tag.name}” becomes another word for it. This cannot be undone.</Intro>
        <div className="mt-3">
          <ApiForm method="POST" path={`${path}/merge`} submit="Merge" done="Merged." goTo="/tags"><MergeField /></ApiForm>
        </div>
      </Section>

      <Section title="Delete">
        <Intro>Only possible when no document has it, also none in the trash.</Intro>
        <Actions>
          <ApiButton method="DELETE" path={path} label="Delete tag" about={tag.name} question={`Delete ${tag.name}?`} goTo="/tags" />
        </Actions>
      </Section>
    </>
  );
}
