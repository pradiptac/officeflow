import type { Metadata } from "next";
import Link from "next/link";
import { LocalDate } from "@/components/local-date";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { busy, ownWarnings, programs, programStates, trouble, unreachable, waiting, type Emails, type Health, type Program } from "@/lib/platform";
import { size } from "@/lib/storage";

export const metadata: Metadata = { title: "Health" };

export default async function HealthPage() {
  const { programs: running, problems, problems_total, backups, warnings, queues, emails } = await load<Health>("/platform/health");
  const alarming = ownWarnings(warnings);
  const work = waiting(queues);
  const down = running.filter((p) => p.status !== "ok").length;
  return (
    <>
      <h1>Health</h1>
      <p className={styles.intro}>{down === 0 && problems_total === 0 && alarming.length === 0 && !backups.late && !backups.note_late ? "Everything works." : "Something needs your attention."}</p>

      {alarming.length > 0 && (
        <section className={styles.section}>
          <h2>Warnings</h2>
          <ul className={styles.list}>
            {alarming.map((w) => (
              <li key={`${w.kind} ${w.program}`} className={styles.row}>
                <span className={styles.what}>{w.text}</span>
                <span className={styles.when}>Since <LocalDate value={w.since} time /></span>
              </li>
            ))}
          </ul>
        </section>
      )}

      <section className={styles.section}>
        <h2>Programs</h2>
        <ul className={styles.list}>
          {running.map((p) => <Row key={`${p.name} ${p.instance}`} program={p} />)}
        </ul>
      </section>

      <section className={styles.section}>
        <h2>Waiting work</h2>
        <p className={`${styles.intro} ${styles.before}`}>Of all organizations together, counted once a minute.</p>
        {work.length === 0 ? <p className={styles.empty}>Nothing waits.</p> : (
          <ul className={styles.list}>
            {work.map((q) => (
              <li key={q.name} className={styles.row}>
                <span className={styles.what}><strong>{q.waiting.toLocaleString("en")}</strong> {q.title}</span>
                {q.oldest && <span className={styles.when}>Since <LocalDate value={q.oldest} time /></span>}
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className={styles.section}>
        <h2>Emails to operators</h2>
        <ul className={styles.list}>
          <Told emails={emails} reachable={running.some((p) => p.name === "platform" && p.status !== "silent" && p.services.mail !== false)} />
        </ul>
      </section>

      <section className={styles.section}>
        <h2>Backups</h2>
        <ul className={styles.list}>
          <li className={styles.row}>
            <span className={styles.what}>
              <strong>Last backup</strong> everything, at another place
              <small>{backups.begun_at ? <><LocalDate value={backups.begun_at} time />, {backups.files.toLocaleString("en")} files, {size(backups.bytes)}</> : "There has never been one."}</small>
            </span>
            <span className={styles.mark} data-tone={backups.late ? "bad" : undefined}>{!backups.begun_at ? "Missing" : backups.late ? "Too old" : "Fresh"}</span>
          </li>
          <li className={styles.row}>
            <span className={styles.what}>
              <strong>List of destroyed documents</strong> so that they do not come back with a backup
              <small>{backups.noted_at ? <>Stored <LocalDate value={backups.noted_at} time /></> : "It was never stored."}</small>
            </span>
            <span className={styles.mark} data-tone={backups.note_late ? "bad" : undefined}>{!backups.noted_at ? "Missing" : backups.note_late ? "Too old" : "Fresh"}</span>
          </li>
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

/** Whether operators learn about all this without looking here. */
function Told({ emails: e, reachable }: { emails: Emails; reachable: boolean }) {
  const trouble = e.people === 0 ? "Nobody would get them." : !e.watching ? "Nobody has looked for problems lately." : !reachable ? "The mail server cannot be reached." : "";
  return (
    <li className={styles.row}>
      <span className={styles.what}>
        If something goes wrong, {e.people === 1 ? "1 operator gets" : `${e.people.toLocaleString("en")} operators get`} an email: what is urgent within minutes, everything else once a day.
        <small>{trouble || (e.last_at ? <>Last one <LocalDate value={e.last_at} time /></> : "None was needed yet.")}</small>
      </span>
      <span className={styles.mark} data-tone={trouble ? "bad" : undefined}>{trouble ? "Does not work" : "Works"}</span>
    </li>
  );
}

function Row({ program: p }: { program: Program }) {
  const { name, what } = programs[p.name] ?? { name: p.name, what: "" };
  return (
    <li className={styles.row}>
      <span className={styles.what}>
        <strong>{name}</strong> {what}
        {p.status !== "silent" && unreachable(p) && <small>{unreachable(p)}</small>}
        {p.status !== "silent" && busy(p) && <small>{busy(p)}</small>}
        {p.status === "silent" && <small>{p.seen_at ? <>Last seen <LocalDate value={p.seen_at} time /></> : "It has never run."}</small>}
      </span>
      <span className={styles.mark} data-tone={p.status === "ok" ? undefined : "bad"}>{programStates[p.status]}</span>
    </li>
  );
}
