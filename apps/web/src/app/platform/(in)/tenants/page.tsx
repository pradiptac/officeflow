import type { Metadata } from "next";
import Link from "next/link";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { share, statuses, type Tenant, type Tenants } from "@/lib/platform";
import { size } from "@/lib/storage";

export const metadata: Metadata = { title: "Organizations" };

type Props = { searchParams: Promise<Record<string, string | string[] | undefined>> };

export default async function TenantList({ searchParams }: Props) {
  const params = await searchParams;
  const text = (name: string) => String(params[name] ?? "").trim();
  const [q, status, cursor] = [text("q").slice(0, 200), text("status") in statuses ? text("status") : "", text("cursor")];
  const plan = text("plan");
  const { tenants, next_cursor } = await load<Tenants>(`/platform/tenants?${new URLSearchParams({ q, status, plan, cursor })}`);
  return (
    <>
      <div className={styles.head}>
        <h1>Organizations</h1>
        <Link className={styles.primary} href="/platform/tenants/new">New organization</Link>
      </div>
      {plan ? <p className={styles.intro}>Only those with one plan. <Link href="/platform/tenants">Show all</Link></p> : <p className={styles.intro}>Everybody who uses this system. You see how much they store, never what.</p>}
      <form className={`${styles.inlineForm} ${styles.after}`} role="search">
        {plan && <input type="hidden" name="plan" value={plan} />}
        <label className={styles.field}>
          Name
          <input type="search" name="q" maxLength={200} defaultValue={q} />
        </label>
        <label className={styles.field}>
          State
          <select name="status" defaultValue={status}>
            <option value="">All</option>
            {Object.entries(statuses).map(([value, name]) => <option key={value} value={value}>{name}</option>)}
          </select>
        </label>
        <button className={styles.primary}>Search</button>
      </form>
      {tenants.length === 0 ? (
        <p className={styles.empty}>{q || status || plan || cursor ? "No organization fits." : "There is no organization yet."}</p>
      ) : (
        <ul className={`${styles.list} ${styles.after}`}>
          {tenants.map((t) => <Row key={t.id} tenant={t} />)}
        </ul>
      )}
      {next_cursor && <Link className={styles.next} href={`/platform/tenants?${new URLSearchParams({ q, status, plan, cursor: next_cursor })}`}>More organizations</Link>}
    </>
  );
}

function Row({ tenant: t }: { tenant: Tenant }) {
  return (
    <li className={styles.row}>
      <span className={styles.what}>
        <Link href={`/platform/tenants/${t.id}`}>{t.name}</Link>
        <small>{t.address.replace(/^https?:\/\//, "")}</small>
        {t.subscription && <small>Plan: {t.subscription.plan_name}</small>}
      </span>
      {t.status !== "active" && <span className={styles.mark} data-tone={t.status === "suspended" ? "bad" : undefined}>{statuses[t.status]}</span>}
      {share(t) >= 0.9 && <span className={styles.mark} data-tone="bad">Almost full</span>}
      <span className={styles.when}>{!t.connected || t.quota_gb === null ? "No file storage yet" : `${size(t.stored)} of ${t.quota_gb.toLocaleString("en")} GB`}</span>
    </li>
  );
}
