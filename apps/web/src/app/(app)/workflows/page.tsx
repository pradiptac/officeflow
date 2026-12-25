import type { Metadata } from "next";
import Link from "next/link";
import styles from "@/components/ui.module.css";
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
        <p className={styles.intro}>You do not have permission to look after workflows. Your own work is under <Link href="/tasks">Tasks</Link>.</p>
      </>
    );
  }
  return (
    <>
      <div className={styles.head}>
        <h1>Workflows</h1>
        {manager && <Link href="/workflows/build" className={styles.quiet}>Build workflows</Link>}
      </div>
      <p className={styles.intro}>Workflows that you look after. A workflow is started on the page of a document.</p>
      <nav aria-label="Which workflows" className={styles.views}>
        {views.map((v) => <Link key={v.show} href={`/workflows?show=${v.show}`} aria-current={v === view ? "page" : undefined}>{v.name}</Link>)}
      </nav>
      {found.instances.length === 0 ? (
        <p className={styles.empty}>{view.empty}</p>
      ) : (
        <ul className={styles.list}>
          {found.instances.map((i) => (
            <li key={i.id} className={styles.row}>
              <span className={styles.what}>
                <Link href={`/workflows/${i.id}`}>{i.document.title}</Link>
                <small>{i.document.number}</small>
              </span>
              <InstanceMarks instance={i} />
              <span className={styles.aside}>{i.name}<small>{i.started_by.name}</small></span>
              <span className={styles.when}><LocalDate value={i.started_at} /></span>
            </li>
          ))}
        </ul>
      )}
      {found.next_cursor && <Link className={styles.next} href={`/workflows?${new URLSearchParams({ show: view.show, cursor: found.next_cursor })}`}>Next page</Link>}
    </>
  );
}
