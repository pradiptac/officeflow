import type { Metadata } from "next";
import Link from "next/link";
import { redirect } from "next/navigation";
import { LocalDate } from "@/components/local-date";
import { Back, Empty, Intro, Next, PageHead, Views } from "@/components/ui/text";
import { buttonVariants } from "@/components/ui/button";
import { Item, ItemAside, ItemContent, ItemList, ItemMeta } from "@/components/ui/item";
import { Badge } from "@/components/ui/badge";
import { load } from "@/lib/api";
import { progress } from "@/lib/destruction";
import { signedIn } from "@/lib/me";
import { documentCount } from "@/lib/retention";
import type { DestructionRequest, Page } from "@/lib/types";

export const metadata: Metadata = { title: "Destruction" };

const views = [
  { show: "open", name: "To decide", empty: "Nobody waits for a decision." },
  { show: "planned", name: "Approved", empty: "No documents will be destroyed." },
  { show: "done", name: "Finished", empty: "Nothing was destroyed yet, and no request was rejected." },
] as const;

type Props = { searchParams: Promise<Partial<Record<"show" | "cursor", string | string[]>>> };

export default async function Destruction({ searchParams }: Props) {
  const [{ may }, params] = await Promise.all([signedIn(), searchParams]);
  if (!may("documents.destroy")) {
    redirect("/retention");
  }
  const view = views.find((v) => v.show === params.show) ?? views[0];
  const { requests, next_cursor } = await load<Page<"requests", DestructionRequest>>(`/destruction-requests?${new URLSearchParams({ show: view.show, cursor: String(params.cursor ?? "") })}`);
  return (
    <>
      {(may("retention.manage") || may("legal_holds.manage")) && <Back href="/retention">Retention</Back>}
      <PageHead>
        <h1>Destruction</h1>
        <Link className={buttonVariants()} href="/retention/destruction/new">Ask for destruction</Link>
      </PageHead>
      <Intro>
        Documents are only destroyed for good when one person asks for it and another one approves. Then there are 7 days in which everybody who may ask can still stop it. A certificate says what is gone.
      </Intro>
      <Views aria-label="Which requests">
        {views.map((v) => <Link key={v.show} href={`/retention/destruction?show=${v.show}`} aria-current={v === view ? "page" : undefined}>{v.name}</Link>)}
      </Views>
      {requests.length === 0 ? (
        <Empty>{view.empty}</Empty>
      ) : (
        <ItemList>
          {requests.map((r) => (
            <Item key={r.id}>
              <ItemContent>
                <Link href={`/retention/destruction/${r.id}`}>{documentCount(r.documents)}</Link>
                <small>{r.reason}</small>
              </ItemContent>
              <Badge>{progress(r)}</Badge>
              <ItemAside>{r.requested_by.name}{r.approved_by && <small>Approved by {r.approved_by.name}</small>}</ItemAside>
              <ItemMeta><LocalDate value={r.requested_at} /></ItemMeta>
            </Item>
          ))}
        </ItemList>
      )}
      {next_cursor && <Next href={`/retention/destruction?${new URLSearchParams({ show: view.show, cursor: next_cursor })}`}>Next page</Next>}
    </>
  );
}
