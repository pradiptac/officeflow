import Link from "next/link";
import { listPath } from "@/lib/documents";
import { tagColour } from "@/lib/tag-colour";
import type { Named } from "@/lib/types";
import styles from "./ui.module.css";

/** Tags that lead to all documents with the same tag. */
export function TagLinks({ tags }: { tags: Named[] }) {
  if (tags.length === 0) {
    return null;
  }
  return (
    <ul className={styles.tags} aria-label="Tags">
      {tags.map((t) => <li key={t.id} data-colour={tagColour(t.id)}><Link href={listPath({ tag: t.id })}>{t.name}</Link></li>)}
    </ul>
  );
}
