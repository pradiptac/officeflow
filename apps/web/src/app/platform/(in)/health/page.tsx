import type { Metadata } from "next";
import Link from "next/link";
import { LocalDate } from "@/components/local-date";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { programs, programStates, trouble, unreachable, type Health, type Program } from "@/lib/platform";

export const metadata: Metadata = { title: "Health" };

export default async function HealthPage() {
  const { programs: running, problems, problems_total } = await load<Health>("/platform/health");
  const down = running.filter((p) => p.status !== "ok").length;
  return (
    <>
      <h1>Health</h1>
      <p className={styles.intro}>{down === 0 && problems_total === 0 ? "Everything works." : "Something needs your attention."}</p>

      <section className={styles.section}>
        <h2>Programs</h2>
        <ul className={styles.list}>
          {running.map((p) => <Row key={`${p.name} ${p.instance}`} program={p} />)}
        </ul>
      </section>

      <section className={styles.section}>
        <h2>Problems in organizations</h2>
        <p className={`${styles.intro} ${styles.before}`}>What the system could not solve by itself. Names of people and documents are left out here; the command “tenantctl problems” tells more.</p>
        {problems.length === 0 ? <p className={styles.empty}>There are none.</p> : (
          <ul className={styles.list}>
            {problems.map((p) => (
              <li key={`${p.tenant_id} ${p.kind}`} className={styles.row}>
                <span className={styles.what}>
                  {trouble(p)}
                  <small><Link href={`/platform/tenants/${p.tenant_id}`}>{p.tenant_name}</Link></small>
                </span>
                <span className={styles.when}>Since <LocalDate value={p.since} time /></span>
              </li>
            ))}
          </ul>
        )}
        {problems_total > problems.length && <p className={styles.empty}>These are the newest {problems.length} of {problems_total.toLocaleString("en")}.</p>}
      </section>
    </>
  );
}

function Row({ program: p }: { program: Program }) {
  const { name, what } = programs[p.name] ?? { name: p.name, what: "" };
  return (
    <li className={styles.row}>
      <span className={styles.what}>
        <strong>{name}</strong> {what}
        {p.status !== "silent" && unreachable(p) && <small>{unreachable(p)}</small>}
        {p.status === "silent" && <small>{p.seen_at ? <>Last seen <LocalDate value={p.seen_at} time /></> : "It has never run."}</small>}
      </span>
      <span className={styles.mark} data-tone={p.status === "ok" ? undefined : "bad"}>{programStates[p.status]}</span>
    </li>
  );
}
