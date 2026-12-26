import Link from "next/link";
import type { ReactNode } from "react";
import type { Document } from "@/lib/types";
import { mark } from "@/lib/workflow";
import { LocalDate } from "./local-date";
import { TagLinks } from "./tag-links";
import styles from "./ui.module.css";

/** Documents as rows. extra adds something at the end of each row. */
export function DocumentList({ documents, extra }: { documents: Document[]; extra?: (d: Document) => ReactNode }) {
  return (
    <ul className={styles.list}>
      {documents.map((d) => (
        <li key={d.id} className={styles.row}>
          <span className={styles.what}>
            <Link href={`/documents/${d.id}`}>{d.title}</Link>
            <small>{d.number}{d.template && `, ${d.template.name}`}</small>
            <TagLinks tags={d.tags} />
          </span>
          {mark(d.workflow, d.version.number) && <span className={styles.mark}>{mark(d.workflow, d.version.number)}</span>}
          {d.classification === "confidential" && <span className={styles.mark}>Confidential</span>}
          {d.archived_at && <span className={styles.mark}>Archived</span>}
          {d.legal_hold && <span className={styles.mark}>Legal hold</span>}
          {d.destruction && <span className={styles.mark} data-tone={d.destruction.due_at ? "bad" : undefined}>{d.destruction.due_at ? "Will be destroyed" : "Destruction requested"}</span>}
          <span className={styles.aside}>{d.department?.name ?? "No department"}<small>{d.owner.name}</small></span>
          <span className={styles.when}><LocalDate value={d.deleted_at ?? d.updated_at} /></span>
          {extra?.(d)}
        </li>
      ))}
    </ul>
  );
}
