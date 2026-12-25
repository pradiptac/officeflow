import type { Metadata } from "next";
import Link from "next/link";
import { redirect } from "next/navigation";
import { ApiForm } from "@/components/api-form";
import styles from "@/components/ui.module.css";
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
      <Link href="/workflows" className={styles.back}>Workflows that were started</Link>
      <h1>Build workflows</h1>
      <p className={styles.intro}>A workflow says who has to check or approve a document, and in which order. People start it on the page of a document.</p>
      {workflows.length === 0 ? (
        <p className={`${styles.empty} ${styles.section}`}>There are no workflows yet. Add the first one below.</p>
      ) : (
        <ul className={`${styles.list} ${styles.section}`}>
          {workflows.map((w) => (
            <li key={w.id} className={styles.row}>
              <span className={styles.what}>
                <Link href={`/workflows/build/${w.id}`}>{w.name}</Link>
                <small>{w.definition ? `Version ${w.version}, ${steps(w.definition.steps)}` : "Not published yet"}</small>
              </span>
              {w.version !== null && w.has_draft && <span className={styles.mark}>Unpublished changes</span>}
              {!w.active && <span className={styles.mark} data-tone="bad">Switched off</span>}
            </li>
          ))}
        </ul>
      )}
      <section className={styles.section}>
        <h2>Add a workflow</h2>
        <ApiForm method="POST" path="/workflow-templates" submit="Add workflow" done="Workflow added. Open it to add steps and to publish it.">
          <label className={styles.field}>
            Name
            <input name="name" required maxLength={200} autoComplete="off" placeholder="Release of contracts" />
          </label>
        </ApiForm>
      </section>
    </>
  );
}

const count = (list: Step[]): number => list.reduce((n, s) => n + 1 + (s.branches ?? []).reduce((m, b) => m + count(b.steps), 0), 0);
const steps = (list: Step[]) => (count(list) === 1 ? "1 step" : `${count(list)} steps`);
