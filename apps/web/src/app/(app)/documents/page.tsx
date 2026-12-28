import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { Fragment } from "react";
import { ApiButton } from "@/components/api-form";
import { DocumentList } from "@/components/document-list";
import { FolderList } from "@/components/folder-list";
import { MoveDocuments } from "@/components/folders";
import { Places } from "@/components/places";
import styles from "@/components/ui.module.css";
import { Empty, Next, PageHead } from "@/components/ui/text";
import { Button, buttonVariants } from "@/components/ui/button";
import { FormField, Hint, Input, Select, inline } from "@/components/ui/field";
import { load } from "@/lib/api";
import { foldersPath, listPath, mayUpload, ownFolders } from "@/lib/documents";
import { signedIn } from "@/lib/me";
import { searchPath } from "@/lib/search";
import { inTreeOrder, wayTo } from "@/lib/tree";
import type { Department, Document, Folders, Page, Template } from "@/lib/types";

export const metadata: Metadata = { title: "Documents" };

type Props = { searchParams: Promise<Partial<Record<"place" | "folder" | "q" | "template" | "tag" | "cursor", string | string[]>>> };

const fixed: Record<string, { name: string; query: Record<string, string>; empty: string }> = {
  "": { name: "All documents", query: {}, empty: "There are no documents yet that you can see." },
  mine: { name: "My documents", query: { owner: "me" }, empty: "You do not own any documents yet." },
  [ownFolders]: { name: "My folders", query: { owner: "me", department: "none" }, empty: "You do not own any documents without a department." },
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
  const folder = String(params.folder ?? "");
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
  const sorted = department !== undefined || place === ownFolders; // there are folders
  const { folders, can_manage } = sorted ? await load<Folders>(foldersPath(place)) : { folders: [], can_manage: false };
  const way = wayTo(folders, folder);
  const current = way.at(-1);
  const loose = sorted && folder === "none";
  if (folder && !current && !loose) {
    notFound();
  }
  const { documents, next_cursor } = await load<Page<"documents", Document>>(`/documents?${new URLSearchParams({ ...(current ? {} : where.query), ...(folder && { folder }), q, template, tag, cursor })}`);
  const tagName = documents[0]?.tags.find((t) => t.id === tag)?.name;
  const filtered = q || template || tag;
  const inside = folder && !current ? [] : folders.filter((f) => f.parent_id === (current?.id ?? null));
  const listed = new Set(documents.map((d) => d.department?.id));
  const targets = nodes.filter((d) => d.can_create || listed.has(d.id) || d.id === place).map(({ id, path }) => ({ id, path }));
  const movable = place !== "trash" && place !== "my-destruction" && documents.some((d) => d.can_edit || d.can_manage);
  const list = documents.length > 0 && (
    <DocumentList
      documents={documents}
      choose={movable}
      extra={place === "trash" ? (d) => <ApiButton method="POST" path={`/documents/${d.id}/restore`} label="Restore" about={d.title} /> : undefined}
    />
  );
  const upload = mayUpload(may, departments);
  const toUpload = new URLSearchParams({ ...(department?.can_create && { department: place }), ...(current && (department ? department.can_create : true) && { folder }) });
  return (
    <>
      <PageHead>
        <h1>Documents</h1>
        {upload && <Link className={buttonVariants()} href={`/documents/upload${toUpload.size > 0 ? `?${toUpload}` : ""}`}>Upload documents</Link>}
      </PageHead>
      <div className={styles.split}>
        <Places departments={nodes.map(({ id, name, depth }) => ({ id, name, depth }))} current={place} over={may("retention.manage") || departments.some((d) => d.can_set_retention)} />
        <section aria-labelledby="place">
          <h2 id="place" className="mb-3 font-medium wrap-anywhere">
            {folder ? <Link href={listPath({ place })}>{where.name}</Link> : where.name}
            {way.slice(0, -1).map((f) => <Fragment key={f.id}> / <Link href={listPath({ place, folder: f.id })}>{f.name}</Link></Fragment>)}
            {folder && <> / {current?.name ?? "Not in a folder"}</>}
          </h2>
          {sorted && !filtered && !cursor && (
            <FolderList key={`${place} ${folder}`} place={place} department={department?.id ?? null} folders={folders} inside={inside} current={current} manage={can_manage && !loose} />
          )}
          {tag && (
            <p className="mb-3 font-medium wrap-anywhere">
              {tagName ? <>With the tag <strong>{tagName}</strong></> : "With one tag"}. <Link href={listPath({ place, folder, q, template })}>Show all tags</Link>
            </p>
          )}
          {may("documents.destroy") && (place === "over" || place === "trash") && (
            <p className="mb-3 font-medium wrap-anywhere">Nothing disappears from here by itself. <Link href="/retention/destruction/new">Ask for destruction</Link></p>
          )}
          <form className={inline} role="search">
            {tag && <input type="hidden" name="tag" value={tag} />}
            {place && <input type="hidden" name="place" value={place} />}
            {folder && <input type="hidden" name="folder" value={folder} />}
            <FormField>
              Title or number
              <Input key={`${place} ${q}`} type="search" name="q" defaultValue={q} />
            </FormField>
            {(templates.length > 0 || template) && (
              <FormField>
                Template
                <Select key={template} name="template" defaultValue={template}>
                  <option value="">Any or none</option>
                  {template && !templates.some((t) => t.id === template) && <option value={template}>{documents[0]?.template?.name ?? "One that is switched off"}</option>}
                  {templates.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
                </Select>
              </FormField>
            )}
            <Button variant="outline">Search here</Button>
          </form>
          {current && <Hint className="mt-3"><Link href={searchPath({ q, department: department?.id, folder })}>Search in this folder and everything inside it</Link>, also in the text of the files.</Hint>}
          <MoveDocuments key={`${place} ${folder} ${cursor}`} documents={movable ? documents : []} places={targets}>
            {list || <Empty>{filtered ? <>Nothing here matches{q ? ` “${q}”` : " this choice"}. <Link href={listPath({ place, folder })}>Show everything here</Link>{q && <> or <Link href={searchPath({ q })}>search everywhere, also inside files</Link></>}</> : folder ? "There are no documents here that you can see." : where.empty}</Empty>}
          </MoveDocuments>
          {next_cursor && <Next href={listPath({ place, folder, q, template, tag, cursor: next_cursor })}>Next page</Next>}
        </section>
      </div>
    </>
  );
}
