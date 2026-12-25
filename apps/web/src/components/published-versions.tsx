import Link from "next/link";
import { LocalDate } from "./local-date";
import styles from "./ui.module.css";

type Props = { path: string; versions: { number: number; published_at: string; published_by: string }[]; current: number | null };

export function PublishedVersions({ path, versions, current }: Props) {
  return (
    <section className={styles.section}>
      <h2>Published versions</h2>
      <ul className={styles.list}>
        {versions.map((v) => (
          <li key={v.number} className={styles.row}>
            <span className={styles.what}>
              <Link href={`${path}?version=${v.number}`}>Version {v.number}</Link>
              <small>{v.published_by}, <LocalDate value={v.published_at} /></small>
            </span>
            {v.number === current && <span className={styles.mark}>In use</span>}
          </li>
        ))}
      </ul>
    </section>
  );
}
