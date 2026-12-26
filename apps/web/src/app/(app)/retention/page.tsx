import type { Metadata } from "next";
import Link from "next/link";
import { redirect } from "next/navigation";
import { ApiForm } from "@/components/api-form";
import { LocalDate } from "@/components/local-date";
import { RuleForm } from "@/components/rule-form";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import { dateFields, describePeriod, documentCount } from "@/lib/retention";
import type { LegalHold, Page, RetentionRule, Template } from "@/lib/types";

export const metadata: Metadata = { title: "Retention" };

const views = [
  { show: "rules", name: "Rules", needs: "retention.manage" },
  { show: "holds", name: "Legal holds", needs: "legal_holds.manage" },
  { show: "released", name: "Released holds", needs: "legal_holds.manage" },
] as const;

type Props = { searchParams: Promise<Partial<Record<"show" | "cursor", string | string[]>>> };

export default async function Retention({ searchParams }: Props) {
  const [{ may }, params] = await Promise.all([signedIn(), searchParams]);
  const allowed = views.filter((v) => may(v.needs));
  const view = allowed.find((v) => v.show === params.show) ?? allowed[0];
  const destroys = may("documents.destroy");
  if (!view && destroys) {
    redirect("/retention/destruction");
  }
  if (!view) {
    return (
      <>
        <h1>Retention</h1>
        <p className={styles.intro}>You do not have permission to change how long documents are kept. The page of each document says what counts for it.</p>
      </>
    );
  }
  return (
    <>
      <h1>Retention</h1>
      <p className={styles.intro}>
        {view.show === "rules"
          ? "Rules say how long documents are kept. When the time is over, the document is listed under Period over. Nothing is deleted by itself: somebody has to ask for destruction, and another person has to approve it."
          : "A legal hold protects documents, for example during a lawsuit. They cannot be deleted, and their details cannot be changed, until every hold on them has ended."}
      </p>
      {(allowed.length > 1 || destroys) && (
        <nav aria-label="What to show" className={styles.views}>
          {allowed.map((v) => <Link key={v.show} href={`/retention?show=${v.show}`} aria-current={v === view ? "page" : undefined}>{v.name}</Link>)}
          {destroys && <Link href="/retention/destruction">Destruction</Link>}
        </nav>
      )}
      {view.show === "rules" ? <Rules /> : <Holds released={view.show === "released"} cursor={String(params.cursor ?? "")} />}
    </>
  );
}

async function Rules() {
  const [{ policies }, { templates }] = await Promise.all([
    load<{ policies: RetentionRule[] }>("/retention-policies?all=true"),
    load<{ templates: Template[] }>("/document-templates"),
  ]);
  return (
    <>
      {policies.length === 0 ? (
        <p className={styles.empty}>There are no rules yet. Add the first one below.</p>
      ) : (
        <ul className={styles.list}>
          {policies.map((r) => (
            <li key={r.id} className={styles.row}>
              <span className={styles.what}>
                <Link href={`/retention/${r.id}`}>{r.name}</Link>
                <small>{describePeriod(r)}</small>
              </span>
              {!r.active && <span className={styles.mark} data-tone="bad">Switched off</span>}
            </li>
          ))}
        </ul>
      )}
      <section className={styles.section}>
        <h2>Add a rule</h2>
        <RuleForm templates={dateFields(templates)} />
      </section>
    </>
  );
}

async function Holds({ released, cursor }: { released: boolean; cursor: string }) {
  const { holds, next_cursor } = await load<Page<"holds", LegalHold>>(`/legal-holds?${new URLSearchParams({ released: String(released), cursor })}`);
  return (
    <>
      {holds.length === 0 ? (
        <p className={styles.empty}>{released ? "No legal hold has been released." : "There is no legal hold. Add one below, then put documents under it on their page."}</p>
      ) : (
        <ul className={styles.list}>
          {holds.map((h) => (
            <li key={h.id} className={styles.row}>
              <span className={styles.what}>
                <Link href={`/retention/holds/${h.id}`}>{h.name}</Link>
                <small>{documentCount(h.documents)}</small>
              </span>
              <span className={styles.aside}>{released ? h.released_by : h.created_by}</span>
              <span className={styles.when}><LocalDate value={h.released_at ?? h.created_at} /></span>
            </li>
          ))}
        </ul>
      )}
      {next_cursor && <Link className={styles.next} href={`/retention?${new URLSearchParams({ show: released ? "released" : "holds", cursor: next_cursor })}`}>Next page</Link>}
      {!released && (
        <section className={styles.section}>
          <h2>Add a legal hold</h2>
          <ApiForm method="POST" path="/legal-holds" submit="Add legal hold" done="Legal hold added. Put documents under it on their page.">
            <label className={styles.field}>
              Name
              <input name="name" required maxLength={200} autoComplete="off" placeholder="Acme against Miller" />
            </label>
            <label className={styles.field}>
              Reason
              <textarea name="reason" data-as="text" required rows={3} maxLength={2000} />
              <small className={styles.hint}>Name and reason stay as they are. Only people who look after legal holds see them.</small>
            </label>
          </ApiForm>
        </section>
      )}
    </>
  );
}
