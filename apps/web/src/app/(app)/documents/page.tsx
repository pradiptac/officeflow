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
import { searchPath } from "@/lib/search";
import { inTreeOrder } from "@/lib/tree";
import type { Department, Document, Page, Template } from "@/lib/types";

export const metadata: Metadata = { title: "Documents" };

type Props = { searchParams: Promise<Partial<Record<"place" | "q" | "template" | "tag" | "cursor", string | string[]>>> };

const fixed: Record<string, { name: string; query: Record<string, string>; empty: string }> = {
  "": { name: "All documents", query: {}, empty: "There are no documents yet that you can see." },
  mine: { name: "My documents", query: { owner: "me" }, empty: "You do not own any documents yet." },
  shared: { name: "Shared with me", query: { shared: "with_me" }, empty: "Nobody has shared a document with you yet." },
  given: { name: "Shared by me", query: { shared: "by_me" }, empty: "You are not sharing any documents. Open one of your documents to share it." },
  outside: { name: "Shared by link", query: { shared: "outside" }, empty: "There is no link for people outside to any document that you manage." },
  archive: { name: "Archive", query: { archive: "true" }, empty: "There are no archived documents that you can see." },
  ending: { name: "Period ends soon", query: { retention: "ending" }, empty: "There is no document that you can see whose retention period ends within 30 days." },
  "my-ending": { name: "My documents whose period ends soon", query: { retention: "ending", owner: "me" }, empty: "There is no document of yours whose retention period ends within 30 days." },
  "my-destruction": { name: "My documents that will be destroyed", query: { destruction: "planned", owner: "me" }, empty: "No document of yours will be destroyed." },
  over: { name: "Period over", query: { retention: "over" }, empty: "There is no document that you can see whose retention period is over." },
  trash: { name: "Trash", query: { trash: "true" }, empty: "There is nothing in the trash that you could restore." },
};

export default async function Documents({ searchParams }: Props) {
  const params = await searchParams;
  const [place, q, cursor] = [String(params.place ?? ""), String(params.q ?? "").trim(), String(params.cursor ?? "")];
  const [template, tag] = [String(params.template ?? ""), String(params.tag ?? "")];
  const [{ may }, { departments }, { templates }] = await Promise.all([
    signedIn(),
    load<{ departments: Department[] }>("/departments"),
    load<{ templates: Template[] }>("/document-templates"),
  ]);
  const nodes = inTreeOrder(departments);
  const department = nodes.find((d) => d.id === place);
  const where = department
    ? { name: department.path, query: { department: place }, empty: "There are no documents here that you can see." }
    : Object.hasOwn(fixed, place) ? fixed[place] : undefined;
  if (!where) {
    notFound();
  }
  const { documents, next_cursor } = await load<Page<"documents", Document>>(`/documents?${new URLSearchParams({ ...where.query, q, template, tag, cursor })}`);
  const tagName = documents[0]?.tags.find((t) => t.id === tag)?.name;
  const filtered = q || template || tag;
  const upload = mayUpload(may, departments);
  return (
    <>
      <div className={styles.head}>
        <h1>Documents</h1>
        {upload && <Link className={styles.primary} href={department?.can_create ? `/documents/upload?department=${place}` : "/documents/upload"}>Upload documents</Link>}
      </div>
      <div className={styles.split}>
        <Places departments={nodes.map(({ id, name, depth }) => ({ id, name, depth }))} current={place} over={may("retention.manage") || departments.some((d) => d.can_set_retention)} />
        <section aria-labelledby="place">
          <h2 id="place" className={styles.place}>{where.name}</h2>
          {tag && (
            <p className={styles.place}>
              {tagName ? <>With the tag <strong>{tagName}</strong></> : "With one tag"}. <Link href={listPath({ place, q, template })}>Show all tags</Link>
            </p>
          )}
          {may("documents.destroy") && (place === "over" || place === "trash") && (
            <p className={styles.place}>Nothing disappears from here by itself. <Link href="/retention/destruction/new">Ask for destruction</Link></p>
          )}
          <form className={styles.inlineForm} role="search">
            {tag && <input type="hidden" name="tag" value={tag} />}
            {place && <input type="hidden" name="place" value={place} />}
            <label className={styles.field}>
              Title or number
              <input key={`${place} ${q}`} type="search" name="q" defaultValue={q} />
            </label>
            {(templates.length > 0 || template) && (
              <label className={styles.field}>
                Template
                <select key={template} name="template" defaultValue={template}>
                  <option value="">Any or none</option>
                  {template && !templates.some((t) => t.id === template) && <option value={template}>{documents[0]?.template?.name ?? "One that is switched off"}</option>}
                  {templates.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
                </select>
              </label>
            )}
            <button className={styles.quiet}>Search here</button>
          </form>
          {documents.length === 0 ? (
            <p className={styles.empty}>{filtered ? <>Nothing here matches{q ? ` “${q}”` : " this choice"}. <Link href={listPath({ place })}>Show everything here</Link>{q && <> or <Link href={searchPath({ q })}>search everywhere, also inside files</Link></>}</> : where.empty}</p>
          ) : (
            <DocumentList
              documents={documents}
              extra={place === "trash" ? (d) => <ApiButton method="POST" path={`/documents/${d.id}/restore`} label="Restore" about={d.title} /> : undefined}
            />
          )}
          {next_cursor && <Link className={styles.next} href={listPath({ place, q, template, tag, cursor: next_cursor })}>Next page</Link>}
        </section>
      </div>
    </>
  );
}
