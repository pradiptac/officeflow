import type { Metadata } from "next";
import Link from "next/link";
import { ApiForm } from "@/components/api-form";
import { TagWords } from "@/components/tag-words";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { listPath } from "@/lib/documents";
import { signedIn } from "@/lib/me";
import { inTreeOrder } from "@/lib/tree";
import type { Department, Page, Tag } from "@/lib/types";

export const metadata: Metadata = { title: "Tags" };

type Tags = Page<"tags", Tag> & { can_create: { everywhere: boolean; departments: string[] } };

export default async function TagsPage({ searchParams }: { searchParams: Promise<Partial<Record<"q" | "cursor", string | string[]>>> }) {
  const params = await searchParams;
  const [q, cursor] = [String(params.q ?? "").trim(), String(params.cursor ?? "")];
  await signedIn();
  const [{ tags, next_cursor, can_create }, { departments }] = await Promise.all([
    load<Tags>(`/tags?${new URLSearchParams({ q, cursor })}`),
    load<{ departments: Department[] }>("/departments"),
  ]);
  const places = inTreeOrder(departments).filter((d) => can_create.departments.includes(d.id));
  return (
    <>
      <h1>Tags</h1>
      <p className={styles.intro}>The words that everybody here uses to describe documents. All of them are visible to everyone in the organization.</p>
      <div className={styles.section}>
        <form className={styles.inlineForm} role="search">
          <label className={styles.field}>
            Tag or another word for it
            <input key={q} type="search" name="q" defaultValue={q} />
          </label>
          <button className={styles.quiet}>Search</button>
        </form>
        {tags.length === 0 ? (
          <p className={styles.empty}>{q ? <>No tag matches “{q}”. <Link href="/tags">Show all tags</Link></> : "There are no tags yet."}</p>
        ) : (
          <ul className={`${styles.list} ${styles.after}`}>
            {tags.map((t) => (
              <li key={t.id} className={styles.row}>
                <span className={styles.what}>
                  {t.can_manage ? <Link href={`/tags/${t.id}`}>{t.name}</Link> : t.name}
                  {t.synonyms.length > 0 && <small>Also: {t.synonyms.join(", ")}</small>}
                </span>
                {t.restricted && <span className={styles.mark}>Restricted</span>}
                {!t.active && <span className={styles.mark} data-tone="bad">Switched off</span>}
                <span className={styles.aside}>{t.department ? `Only ${t.department.name}` : "All departments"}</span>
                <Link href={listPath({ tag: t.id })} aria-label={`Documents with the tag ${t.name}`}>{t.documents === null ? "Documents" : t.documents === 1 ? "1 document" : `${t.documents} documents`}</Link>
              </li>
            ))}
          </ul>
        )}
        {next_cursor && <Link className={styles.next} href={`/tags?${new URLSearchParams({ q, cursor: next_cursor })}`}>Next page</Link>}
      </div>
      {(can_create.everywhere || places.length > 0) && (
        <section className={styles.section}>
          <h2>Add a tag</h2>
          <ApiForm method="POST" path="/tags" submit="Add tag" done="Tag added.">
            <TagWords />
            <label className={styles.field}>
              For documents of
              <select name="department_id">
                {can_create.everywhere && <option value="">All departments</option>}
                {places.map((d) => <option key={d.id} value={d.id}>{d.path} and below</option>)}
              </select>
            </label>
            <label className={styles.check}>
              <input type="checkbox" name="restricted" /> Restricted: only people who manage this tag can add and remove it
            </label>
          </ApiForm>
        </section>
      )}
    </>
  );
}
