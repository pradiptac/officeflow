import type { Metadata } from "next";
import Link from "next/link";
import { AbsenceForm } from "@/components/absence";
import { LocalDate } from "@/components/local-date";
import { TaskList } from "@/components/task-list";
import styles from "@/components/ui.module.css";
import { load, tryLoad } from "@/lib/api";
import { signedIn } from "@/lib/me";
import type { Absence, MyTask, Page } from "@/lib/types";
import { answers } from "@/lib/workflow";

export const metadata: Metadata = { title: "Tasks" };

const thanks = new Map([
  ["approve", "You have approved it."],
  ["review", "Your review is saved."],
  ["return", "You have sent it back."],
  ["reject", "You have rejected it."],
  ["given", "Somebody else has the task now."],
]);

type Props = { searchParams: Promise<Partial<Record<"show" | "answer" | "cursor", string | string[]>>> };

export default async function Tasks({ searchParams }: Props) {
  const params = await searchParams;
  const done = params.show === "done";
  const query = new URLSearchParams({ show: done ? "done" : "open", cursor: String(params.cursor ?? "") });
  const { me, may } = await signedIn();
  const [{ tasks, next_cursor }, { absence }, looksAfter] = await Promise.all([
    load<Page<"tasks", MyTask>>(`/workflow-tasks?${query}`),
    load<{ absence: Absence | null }>(`/users/${me.user.id}/absence`),
    may("workflows.manage") ? null : tryLoad("/workflow-instances?limit=1"), // maybe those of one department
  ]);
  const answered = thanks.get(String(params.answer));
  const more = next_cursor && <Link className={styles.next} href={`/tasks?${new URLSearchParams({ show: done ? "done" : "open", cursor: next_cursor })}`}>Next page</Link>;
  return (
    <>
      <h1>Tasks</h1>
      <p className={styles.intro}>Documents that you should approve, review or correct.</p>
      {answered && <p role="status" className={`${styles.done} ${styles.after}`}>{answered}</p>}
      <nav aria-label="Which tasks" className={styles.views}>
        <Link href="/tasks" aria-current={done ? undefined : "page"}>Open</Link>
        <Link href="/tasks?show=done" aria-current={done ? "page" : undefined}>Done by me</Link>
      </nav>
      {tasks.length === 0 ? (
        <p className={styles.empty}>{done ? "You have not answered any task yet, or you can no longer see the documents." : "Nothing waits for you."}</p>
      ) : done ? (
        <ul className={styles.list}>
          {tasks.map((t) => (
            <li key={t.id} className={styles.row}>
              <span className={styles.what}>
                <Link href={`/workflows/${t.instance_id}`}>{t.document.title}</Link>
                <small>{t.step || "Corrections"}, {t.workflow}</small>
              </span>
              {t.state !== "closed" && <span className={styles.aside}>{`You ${answers[t.state].replace(/^has/, "have")}`}</span>}
              {t.ended_at && <span className={styles.when}><LocalDate value={t.ended_at} /></span>}
            </li>
          ))}
        </ul>
      ) : (
        <TaskList tasks={tasks} />
      )}
      {more}
      {looksAfter !== null && <p className={styles.after}><Link href="/workflows">Workflows that you look after</Link></p>}

      <section className={styles.section}>
        <h2>When you are away</h2>
        <AbsenceForm user={me.user.id} absence={absence} />
      </section>
    </>
  );
}
