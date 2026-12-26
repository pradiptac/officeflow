import type { Metadata } from "next";
import Link from "next/link";
import { Empty, Intro, Next, PageHead, Views } from "@/components/ui/text";
import { buttonVariants } from "@/components/ui/button";
import { Item, ItemAside, ItemContent, ItemList, ItemMeta } from "@/components/ui/item";
import { LocalDate } from "@/components/local-date";
import { InstanceMarks } from "@/components/workflow-progress";
import { load, tryLoad } from "@/lib/api";
import { signedIn } from "@/lib/me";
import type { Instance, Page } from "@/lib/types";

export const metadata: Metadata = { title: "Workflows" };

const views = [
  { show: "running", name: "Running", empty: "No workflow is running." },
  { show: "needs_help", name: "Need help", empty: "All running workflows can go on by themselves." },
  { show: "overdue", name: "Overdue", empty: "Nothing is overdue." },
  { show: "all", name: "All", empty: "No workflow was started yet. You start one on the page of a document." },
] as const;

type Props = { searchParams: Promise<Partial<Record<"show" | "cursor", string | string[]>>> };

export default async function Workflows({ searchParams }: Props) {
  const params = await searchParams;
  const view = views.find((v) => v.show === params.show) ?? views[0];
  const path = `/workflow-instances?${new URLSearchParams({ show: view.show, cursor: String(params.cursor ?? "") })}`;
  // Without the permission for everything it may still be there for a department.
  const manager = (await signedIn()).may("workflows.manage");
  const found = manager ? await load<Page<"instances", Instance>>(path) : await tryLoad<Page<"instances", Instance>>(path);
  if (!found) {
    return (
      <>
        <h1>Workflows</h1>
        <Intro>You do not have permission to look after workflows. Your own work is under <Link href="/tasks">Tasks</Link>.</Intro>
      </>
    );
  }
  return (
    <>
      <PageHead>
        <h1>Workflows</h1>
        {manager && <Link href="/workflows/build" className={buttonVariants({ variant: "outline" })}>Build workflows</Link>}
      </PageHead>
      <Intro>Workflows that you look after. A workflow is started on the page of a document.</Intro>
      <Views aria-label="Which workflows">
        {views.map((v) => <Link key={v.show} href={`/workflows?show=${v.show}`} aria-current={v === view ? "page" : undefined}>{v.name}</Link>)}
      </Views>
      {found.instances.length === 0 ? (
        <Empty>{view.empty}</Empty>
      ) : (
        <ItemList>
          {found.instances.map((i) => (
            <Item key={i.id}>
              <ItemContent>
                <Link href={`/workflows/${i.id}`}>{i.document.title}</Link>
                <small>{i.document.number}</small>
              </ItemContent>
              <InstanceMarks instance={i} />
              <ItemAside>{i.name}<small>{i.started_by.name}</small></ItemAside>
              <ItemMeta><LocalDate value={i.started_at} /></ItemMeta>
            </Item>
          ))}
        </ItemList>
      )}
      {found.next_cursor && <Next href={`/workflows?${new URLSearchParams({ show: view.show, cursor: found.next_cursor })}`}>Next page</Next>}
    </>
  );
}
