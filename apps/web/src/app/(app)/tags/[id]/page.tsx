import type { Metadata } from "next";
import Link from "next/link";
import { redirect } from "next/navigation";
import { ApiButton, ApiForm } from "@/components/api-form";
import { MergeField } from "@/components/merge-field";
import { TagWords } from "@/components/tag-words";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { listPath } from "@/lib/documents";
import { signedIn } from "@/lib/me";
import type { Tag } from "@/lib/types";

export const metadata: Metadata = { title: "Tag" };

export default async function TagPage({ params }: { params: Promise<{ id: string }> }) {
  await signedIn();
  const path = `/tags/${encodeURIComponent((await params).id)}`;
  const tag = await load<Tag>(path);
  if (!tag.can_manage) {
    redirect("/tags");
  }
  const used = tag.documents === 1 ? "1 document has it" : `${tag.documents} documents have it`;
  return (
    <>
      <Link href="/tags" className={styles.back}>All tags</Link>
      <h1>{tag.name}</h1>
      <p className={styles.intro}>
        For documents of {tag.department ? `${tag.department.name} and the departments below it` : "all departments"}. <Link href={listPath({ tag: tag.id })}>{used}</Link>, not counting the trash.
      </p>

      <section className={styles.section}>
        <h2>Change</h2>
        <ApiForm method="PATCH" path={path} submit="Save tag" done="Saved." keep>
          <TagWords tag={tag} />
          <label className={styles.check}>
            <input type="checkbox" name="restricted" defaultChecked={tag.restricted} /> Restricted: only people who manage this tag can add and remove it
          </label>
          <label className={styles.check}>
            <input type="checkbox" name="active" defaultChecked={tag.active} /> Can be added to documents. Otherwise it only stays where it is
          </label>
        </ApiForm>
      </section>

      <section className={styles.section}>
        <h2>Merge into another tag</h2>
        <p className={styles.intro}>All documents get the other tag instead, and “{tag.name}” becomes another word for it. This cannot be undone.</p>
        <div className={styles.after}>
          <ApiForm method="POST" path={`${path}/merge`} submit="Merge" done="Merged." goTo="/tags"><MergeField /></ApiForm>
        </div>
      </section>

      <section className={styles.section}>
        <h2>Delete</h2>
        <p className={styles.intro}>Only possible when no document has it, also none in the trash.</p>
        <div className={styles.actions}>
          <ApiButton method="DELETE" path={path} label="Delete tag" about={tag.name} question={`Delete ${tag.name}?`} goTo="/tags" />
        </div>
      </section>
    </>
  );
}
