import { tryLoad } from "@/lib/api";
import type { Upload } from "@/lib/types";
import { problemOf } from "@/lib/upload";
import { LocalDate } from "./local-date";
import styles from "./ui.module.css";

/** Earlier uploads that did not become documents, for people who did not wait for the result. */
export async function OpenUploads() {
  const uploads = (await tryLoad<{ uploads: Upload[] }>("/uploads"))?.uploads.filter((u) => u.state !== "waiting") ?? [];
  if (uploads.length === 0) {
    return null;
  }
  return (
    <section className={styles.section}>
      <h2>Your uploads of the last days without a document</h2>
      <ul className={styles.list}>
        {uploads.map((u) => (
          <li key={u.id} className={styles.row}>
            <span className={styles.what}>
              {u.name}
              <small className={problemOf(u) ? styles.problem : undefined}>{problemOf(u) ?? "It is still being checked for malware."}</small>
            </span>
            <LocalDate value={u.created_at} />
          </li>
        ))}
      </ul>
    </section>
  );
}
