import type { Tag } from "@/lib/types";
import styles from "./ui.module.css";

/** The name and the synonyms of a tag. */
export function TagWords({ tag }: { tag?: Tag }) {
  return (
    <>
      <label className={styles.field}>
        Name
        <input name="name" defaultValue={tag?.name} required maxLength={100} autoComplete="off" />
      </label>
      <label className={styles.field}>
        Other words for it, one per line (optional)
        <textarea name="synonyms" data-as="lines" defaultValue={tag?.synonyms.join("\n")} rows={3} />
        <small className={styles.hint}>Whoever types one of these words finds the tag.</small>
      </label>
    </>
  );
}
