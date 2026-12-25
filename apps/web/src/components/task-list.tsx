import Link from "next/link";
import type { MyTask } from "@/lib/types";
import { isLate, request } from "@/lib/workflow";
import { LocalDate } from "./local-date";
import styles from "./ui.module.css";

/** Tasks that wait for the signed-in person. They are answered on the page of the document. */
export function TaskList({ tasks }: { tasks: MyTask[] }) {
  return (
    <ul className={styles.list}>
      {tasks.map((t) => (
        <li key={t.id} className={styles.row}>
          <span className={styles.what}>
            <Link href={`/documents/${t.document.id}`}>{t.document.title}</Link>
            <small>{request(t)}{t.for && `, instead of ${t.for.name}`}</small>
          </span>
          <span className={styles.aside}>{t.workflow}<small>{t.document.number}</small></span>
          {t.due_at === null ? (
            <span className={styles.when}>since <LocalDate value={t.created_at} /></span>
          ) : isLate(t.due_at) ? (
            <span className={styles.mark} data-tone="bad">Was due on <LocalDate value={t.due_at} /></span>
          ) : (
            <span className={styles.when}>due on <LocalDate value={t.due_at} /></span>
          )}
        </li>
      ))}
    </ul>
  );
}
