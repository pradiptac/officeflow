import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { ApiButton } from "@/components/api-form";
import { DocumentList } from "@/components/document-list";
import { Places } from "@/components/places";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { listPath, mayUpload } from "@/lib/documents";
import { signedIn } from "@/lib/me";
import { inTreeOrder } from "@/lib/tree";
import type { Department, Document, Page } from "@/lib/types";

export const metadata: Metadata = { title: "Documents" };

type Props = { searchParams: Promise<Partial<Record<"place" | "q" | "cursor", string | string[]>>> };

const fixed: Record<string, { name: string; query: Record<string, string>; empty: string }> = {
  "": { name: "All documents", query: {}, empty: "There are no documents yet that you can see." },
  mine: { name: "My documents", query: { owner: "me" }, empty: "You do not own any documents yet." },
  shared: { name: "Shared with me", query: { shared: "with_me" }, empty: "Nobody has shared a document with you yet." },
  given: { name: "Shared by me", query: { shared: "by_me" }, empty: "You are not sharing any documents. Open one of your documents to share it." },
  trash: { name: "Trash", query: { trash: "true" }, empty: "There is nothing in the trash that you could restore." },
};

export default async function Documents({ searchParams }: Props) {
  const params = await searchParams;
  const [place, q, cursor] = [String(params.place ?? ""), String(params.q ?? "").trim(), String(params.cursor ?? "")];
  const [{ may }, { departments }] = await Promise.all([signedIn(), load<{ departments: Department[] }>("/departments")]);
  const nodes = inTreeOrder(departments);
  const department = nodes.find((d) => d.id === place);
  const where = department
    ? { name: department.path, query: { department: place }, empty: "There are no documents here that you can see." }
    : Object.hasOwn(fixed, place) ? fixed[place] : undefined;
  if (!where) {
    notFound();
  }
  const { documents, next_cursor } = await load<Page<"documents", Document>>(`/documents?${new URLSearchParams({ ...where.query, q, cursor })}`);
  const upload = mayUpload(may, departments);
  return (
    <>
      <div className={styles.head}>
        <h1>Documents</h1>
        {upload && <Link className={styles.primary} href={department?.can_create ? `/documents/upload?department=${place}` : "/documents/upload"}>Upload documents</Link>}
      </div>
      <div className={styles.split}>
        <Places departments={nodes.map(({ id, name, depth }) => ({ id, name, depth }))} current={place} />
        <section aria-labelledby="place">
          <h2 id="place" className={styles.place}>{where.name}</h2>
          <form className={styles.inlineForm} role="search">
            {place && <input type="hidden" name="place" value={place} />}
            <label className={styles.field}>
              Title or number
              <input key={`${place} ${q}`} type="search" name="q" defaultValue={q} />
            </label>
            <button className={styles.quiet}>Search here</button>
          </form>
          {documents.length === 0 ? (
            <p className={styles.empty}>{q ? <>Nothing here matches “{q}”. <Link href={listPath({ place })}>Show everything here</Link></> : where.empty}</p>
          ) : (
            <DocumentList
              documents={documents}
              extra={place === "trash" ? (d) => <ApiButton method="POST" path={`/documents/${d.id}/restore`} label="Restore" about={d.title} /> : undefined}
            />
          )}
          {next_cursor && <Link className={styles.next} href={listPath({ place, q, cursor: next_cursor })}>Next page</Link>}
        </section>
      </div>
    </>
  );
}
