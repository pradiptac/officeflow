import type { Metadata } from "next";
import Link from "next/link";
import { redirect } from "next/navigation";
import { ApiForm } from "@/components/api-form";
import { ChooseAll } from "@/components/choose-all";
import { LocalDate } from "@/components/local-date";
import { Back, Empty, Intro, Next } from "@/components/ui/text";
import { Checkbox, FormField, Hint, Input, Textarea, inline } from "@/components/ui/field";
import { Button } from "@/components/ui/button";
import { Item, ItemContent, ItemList } from "@/components/ui/item";
import { load } from "@/lib/api";
import { since } from "@/lib/destruction";
import { signedIn } from "@/lib/me";
import type { Document, Page } from "@/lib/types";

export const metadata: Metadata = { title: "Ask for destruction" };

type Props = { searchParams: Promise<Partial<Record<"q" | "cursor", string | string[]>>> };

export default async function AskForDestruction({ searchParams }: Props) {
  const [{ may }, params] = await Promise.all([signedIn(), searchParams]);
  if (!may("documents.destroy")) {
    redirect("/retention");
  }
  const [q, cursor] = [String(params.q ?? "").trim(), String(params.cursor ?? "")];
  const { documents, next_cursor } = await load<Page<"documents", Document>>(`/documents?${new URLSearchParams({ destruction: "possible", limit: "100", q, cursor })}`);
  return (
    <>
      <Back href="/retention/destruction">Destruction</Back>
      <h1>Ask for destruction</h1>
      <Intro className="mb-4">
        Here are the documents that you can see whose retention period is over, and those without a retention rule that have been in the trash for 30 days. Documents under a legal hold or in a workflow are missing, and those that somebody has already asked for.
      </Intro>
      <form className={inline} role="search">
        <FormField>
          Title or number
          <Input key={q} type="search" name="q" defaultValue={q} />
        </FormField>
        <Button variant="outline">Search here</Button>
      </form>
      {documents.length === 0 ? (
        <Empty>{q ? <>Nothing here matches “{q}”. <Link href="/retention/destruction/new">Show everything</Link></> : "At the moment there is nothing that could be destroyed."}</Empty>
      ) : (
        <ApiForm key={`${q} ${cursor}`} method="POST" path="/destruction-requests" submit="Send request" done="Sent." follow="/retention/destruction" keep>
          <ChooseAll name="document_ids[]" label={next_cursor || cursor ? "Choose all on this page" : "Choose all"} />
          <ItemList>
            {documents.map((d) => {
              const { text, day } = since(d);
              return (
                <Item key={d.id}>
                  <Checkbox id={d.id} name="document_ids[]" value={d.id} aria-labelledby={`${d.id}-title`} />
                  <ItemContent>
                    <Link id={`${d.id}-title`} href={`/documents/${d.id}`}>{d.title}</Link>
                    <small>{[d.number, d.owner.name, d.retention?.name].filter(Boolean).join(", ")}</small>
                    <small>{text} {day && <LocalDate value={day} />}</small>
                  </ItemContent>
                </Item>
              );
            })}
          </ItemList>
          <FormField>
            Why can they be destroyed?
            <Textarea name="reason" data-as="text" required rows={3} maxLength={2000} />
            <Hint as="small">The reason stays in the certificate. Another person has to approve the request.</Hint>
          </FormField>
        </ApiForm>
      )}
      {next_cursor && <Next href={`/retention/destruction/new?${new URLSearchParams({ q, cursor: next_cursor })}`}>Next page</Next>}
    </>
  );
}
