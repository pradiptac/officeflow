import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import type { ReactNode } from "react";
import { ApiButton, ApiForm } from "@/components/api-form";
import { LocalDate } from "@/components/local-date";
import { PersonField } from "@/components/person-field";
import { Preview } from "@/components/preview";
import styles from "@/components/ui.module.css";
import { VersionForm } from "@/components/uploads";
import { load } from "@/lib/api";
import { classifications, listPath } from "@/lib/documents";
import { signedIn } from "@/lib/me";
import { size } from "@/lib/storage";
import { inTreeOrder } from "@/lib/tree";
import type { Department, Document, Version } from "@/lib/types";

export const metadata: Metadata = { title: "Document" };

type Props = { params: Promise<{ id: string }>; searchParams: Promise<{ version?: string | string[] }> };

export default async function DocumentPage({ params, searchParams }: Props) {
  const path = `/documents/${encodeURIComponent((await params).id)}`;
  await signedIn();
  const [document, { versions }, { departments }] = await Promise.all([
    load<Document>(path),
    load<{ versions: Version[] }>(`${path}/versions`),
    load<{ departments: Department[] }>("/departments"),
  ]);
  const wanted = (await searchParams).version;
  const shown = wanted === undefined ? document.version : versions.find((v) => String(v.number) === wanted);
  if (!shown) {
    notFound();
  }
  const { title, department, classification, revision } = document;
  if (document.deleted_at) {
    return (
      <>
        <Link href={listPath({ place: "trash" })} className={styles.back}>Trash</Link>
        <h1>{title}</h1>
        <p className={styles.intro}>
          {document.number} is in the trash since <LocalDate value={document.deleted_at} />. To open or change it, restore it first.
        </p>
        <div className={styles.actions}>
          <ApiButton method="POST" path={`${path}/restore`} label="Restore" about={title} />
        </div>
      </>
    );
  }
  const old = shown.number !== document.version.number;
  const places = inTreeOrder(departments).filter((d) => d.can_create || d.id === department?.id);
  return (
    <>
      <Link href={listPath({ place: department?.id })} className={styles.back}>{department?.name ?? "All documents"}</Link>
      <div className={styles.head}>
        <h1>{title}</h1>
        <a className={styles.primary} href={`/api/v1${path}/versions/${shown.number}/content`} download>{old ? `Download version ${shown.number}` : "Download"}</a>
      </div>
      {old && <p className={styles.intro}>This is version {shown.number}, not the current one. <Link href={path}>Show the current version</Link></p>}

      <div className={styles.sheets}>
        <section aria-label="Preview">
          <Preview key={shown.number} path={`/api/v1${path}/versions/${shown.number}/preview`} version={shown} />
        </section>
        <section aria-label="Details">
          <dl className={`${styles.facts} ${styles.first}`}>
            <div><dt>Number</dt><dd>{document.number}</dd></div>
            <div><dt>Owner</dt><dd>{document.owner.name}</dd></div>
            <div><dt>Department</dt><dd>{department?.name ?? "None"}</dd></div>
            <div><dt>Seen by</dt><dd>{department ? classifications[classification] : "The owner"}</dd></div>
            <div><dt>Added</dt><dd><LocalDate value={document.created_at} /></dd></div>
            <div><dt>File</dt><dd>{shown.name} ({size(shown.size)})</dd></div>
          </dl>
          {document.description && <p className={styles.text}>{document.description}</p>}
        </section>
      </div>

      <section className={styles.section}>
        <h2>Versions</h2>
        <ul className={styles.list}>
          {versions.map((v) => (
            <li key={v.number} className={styles.row}>
              <span className={styles.what}>
                <Link href={v.number === document.version.number ? path : `${path}?version=${v.number}`} aria-current={v.number === shown.number || undefined}>Version {v.number}</Link>
                <small>{v.created_by.name}, <LocalDate value={v.created_at} />, {size(v.size)}</small>
                {v.comment && <span className={styles.text}>{v.comment}</span>}
              </span>
              {v.number === document.version.number && <span className={styles.mark}>Current</span>}
              <a href={`/api/v1${path}/versions/${v.number}/content`} download aria-label={`Download version ${v.number}`}>Download</a>
            </li>
          ))}
        </ul>
      </section>

      {(document.can_edit || document.can_manage) && (
        <section className={styles.section}>
          <h2>Change</h2>
          {document.can_edit && (
            <>
              <Fold title="Add a new version"><VersionForm document={document.id} /></Fold>
              <Fold title="Title and description">
                <ApiForm method="PATCH" path={path} fixed={{ revision }} submit="Save" done="Saved." keep>
                  <label className={styles.field}>
                    Title
                    <input name="title" defaultValue={title} required maxLength={500} autoComplete="off" />
                  </label>
                  <label className={styles.field}>
                    Description
                    <textarea name="description" data-as="text" defaultValue={document.description} rows={4} maxLength={5000} />
                  </label>
                </ApiForm>
              </Fold>
            </>
          )}
          {document.can_manage && (
            <>
              <Fold title="Department and who can see it">
                <ApiForm method="PATCH" path={path} fixed={{ revision }} submit="Save access" done="Saved." keep>
                  <label className={styles.field}>
                    Department
                    <select name="department_id" defaultValue={department?.id ?? ""}>
                      <option value="">None, only for the owner</option>
                      {places.map((d) => <option key={d.id} value={d.id}>{d.path}</option>)}
                    </select>
                  </label>
                  <label className={styles.field}>
                    Seen by
                    <select name="classification" defaultValue={classification}>
                      <option value="internal">Everyone in the department</option>
                      <option value="confidential">Confidential: only owner, managers and people with a role</option>
                    </select>
                  </label>
                  <p>The number stays the same. You may lose access yourself.</p>
                </ApiForm>
              </Fold>
              <Fold title="Give it to another owner">
                <ApiForm method="PATCH" path={path} fixed={{ revision }} submit="Change owner" done="The document has a new owner.">
                  <PersonField label="New owner" name="owner_id" />
                  <p>{document.owner.name} may lose access.</p>
                </ApiForm>
              </Fold>
              <div className={styles.actions}>
                <ApiButton
                  method="DELETE"
                  path={path}
                  label="Move to trash"
                  about={title}
                  question={`Move ${title} to the trash?`}
                  detail="Nobody can open it there. You can restore it at any time."
                  goTo={listPath({ place: department?.id })}
                />
              </div>
            </>
          )}
        </section>
      )}
    </>
  );
}

function Fold({ title, children }: { title: string; children: ReactNode }) {
  return (
    <details className={styles.fold}>
      <summary>{title}</summary>
      <div>{children}</div>
    </details>
  );
}
