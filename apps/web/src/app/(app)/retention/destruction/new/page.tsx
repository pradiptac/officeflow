import type { Metadata } from "next";
import Link from "next/link";
import { redirect } from "next/navigation";
import { ApiForm } from "@/components/api-form";
import { ChooseAll } from "@/components/choose-all";
import { LocalDate } from "@/components/local-date";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { since } from "@/lib/destruction";
import { signedIn } from "@/lib/me";
import type { Document, Page } from "@/lib/types";

export const metadata: Metadata = { title: "Ask for destruction" };

type Props = { searchParams: Promise<Partial<Record<"q" | "cursor", string | string[]>>> };

export default async function AskForDestruction({ searchParams }: Props) {
  const [{ may }, params] = await Promise.all([signedIn(), searchParams]);
  if (!may("documents.destroy")) {
    redirect("/retention");
  }
  const [q, cursor] = [String(params.q ?? "").trim(), String(params.cursor ?? "")];
  const { documents, next_cursor } = await load<Page<"documents", Document>>(`/documents?${new URLSearchParams({ destruction: "possible", limit: "100", q, cursor })}`);
  return (
    <>
      <Link href="/retention/destruction" className={styles.back}>Destruction</Link>
      <h1>Ask for destruction</h1>
      <p className={`${styles.intro} ${styles.between}`}>
        Here are the documents that you can see whose retention period is over, and those without a retention rule that have been in the trash for 30 days. Documents under a legal hold or in a workflow are missing, and those that somebody has already asked for.
      </p>
      <form className={styles.inlineForm} role="search">
        <label className={styles.field}>
          Title or number
          <input key={q} type="search" name="q" defaultValue={q} />
        </label>
        <button className={styles.quiet}>Search here</button>
      </form>
      {documents.length === 0 ? (
        <p className={styles.empty}>{q ? <>Nothing here matches “{q}”. <Link href="/retention/destruction/new">Show everything</Link></> : "At the moment there is nothing that could be destroyed."}</p>
      ) : (
        <ApiForm key={`${q} ${cursor}`} method="POST" path="/destruction-requests" submit="Send request" done="Sent." follow="/retention/destruction" keep>
          <ChooseAll name="document_ids[]" label={next_cursor || cursor ? "Choose all on this page" : "Choose all"} />
          <ul className={styles.list}>
            {documents.map((d) => {
              const { text, day } = since(d);
              return (
                <li key={d.id} className={styles.row}>
                  <input id={d.id} className={styles.box} type="checkbox" name="document_ids[]" value={d.id} aria-labelledby={`${d.id}-title`} />
                  <span className={styles.what}>
                    <Link id={`${d.id}-title`} href={`/documents/${d.id}`}>{d.title}</Link>
                    <small>{[d.number, d.owner.name, d.retention?.name].filter(Boolean).join(", ")}</small>
                    <small>{text} {day && <LocalDate value={day} />}</small>
                  </span>
                </li>
              );
            })}
          </ul>
          <label className={styles.field}>
            Why can they be destroyed?
            <textarea name="reason" data-as="text" required rows={3} maxLength={2000} />
            <small className={styles.hint}>The reason stays in the certificate. Another person has to approve the request.</small>
          </label>
        </ApiForm>
      )}
      {next_cursor && <Link className={styles.next} href={`/retention/destruction/new?${new URLSearchParams({ q, cursor: next_cursor })}`}>Next page</Link>}
    </>
  );
}
