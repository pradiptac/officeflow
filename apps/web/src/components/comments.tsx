import Link from "next/link";
import type { Comment, Document, Page } from "@/lib/types";
import { ApiButton, ApiForm } from "./api-form";
import { LocalDate } from "./local-date";
import styles from "./ui.module.css";

type Props = {
  document: Pick<Document, "id" | "version" | "can_comment">;
  version: number; // the one that is shown
  found: Page<"comments", Comment>;
  earlier: boolean; // not the newest ones
};

/** What people wrote about a document, the newest first, and a place to write more. */
export function Comments({ document, version, found: { comments, next_cursor }, earlier }: Props) {
  const page = `/documents/${document.id}`;
  const address = (cursor?: string) => {
    const query = new URLSearchParams({ ...(version !== document.version.number && { version: String(version) }), ...(cursor && { comments: cursor }) });
    return `${page}${query.size > 0 ? `?${query}` : ""}#comments`;
  };
  return (
    <section className={styles.section} aria-labelledby="comments">
      <h2 id="comments">Comments</h2>
      {document.can_comment && !earlier && (
        <ApiForm method="POST" path={`${page}/comments`} fixed={{ version }} submit="Add comment" done="Your comment was added.">
          <label className={styles.field}>
            Write a comment
            <textarea name="text" data-as="text" rows={3} maxLength={4000} required aria-describedby="who-reads" />
          </label>
          <p id="who-reads" className={styles.hint}>Everybody who can see this document can read it. You cannot change it later, only remove it.</p>
        </ApiForm>
      )}
      {earlier && <p className={styles.intro}>These are earlier comments. <Link href={address()}>Show the newest</Link></p>}
      {comments.length === 0 ? (
        !earlier && !document.can_comment && <p className={styles.empty}>Nobody has written anything.</p>
      ) : (
        <ol className={styles.comments} aria-label="Comments, the newest first">
          {comments.map((c) => (
            <li key={c.id}>
              <p className={styles.byline}>
                <strong>{c.author.name}</strong>
                <span><LocalDate value={c.created_at} time />, about version {c.version}</span>
              </p>
              {c.removed_at ? (
                <p className={styles.empty}>Removed by {c.removed_by?.id === c.author.id ? "the author" : c.removed_by?.name}, <LocalDate value={c.removed_at} /></p>
              ) : (
                <p className={styles.text}>{c.text}</p>
              )}
              {c.can_remove && (
                <ApiButton
                  method="DELETE"
                  path={`${page}/comments/${c.id}`}
                  label="Remove"
                  about={`comment by ${c.author.name}`}
                  question="Remove this comment?"
                  detail="Its text is deleted for good. Others still see that there was a comment."
                />
              )}
            </li>
          ))}
        </ol>
      )}
      {next_cursor && <Link className={styles.next} href={address(next_cursor)}>Earlier comments</Link>}
    </section>
  );
}
