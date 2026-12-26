import type { Metadata } from "next";
import Link from "next/link";
import { Export } from "@/components/export";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { lastMonths, monthName, type UsedMonth } from "@/lib/platform";
import { size } from "@/lib/storage";
import type { Page } from "@/lib/types";

export const metadata: Metadata = { title: "Usage" };

type Props = { searchParams: Promise<Record<string, string | string[] | undefined>> };

export default async function UsagePage({ searchParams }: Props) {
  const params = await searchParams;
  const months = lastMonths(24);
  const month = months.find((m) => m === params.month) ?? months[0] ?? "";
  const { tenants, next_cursor } = await load<Page<"tenants", UsedMonth>>(`/platform/usage/month?${new URLSearchParams({ month, cursor: String(params.cursor ?? "") })}`);
  return (
    <>
      <h1>Usage</h1>
      <p className={styles.intro}>What each organization has used in a month, for your invoices. Of each day the highest value counts; disabled people do not.</p>
      <form className={`${styles.inlineForm} ${styles.after}`}>
        <label className={styles.field}>
          Month
          <select key={month} name="month" defaultValue={month}>
            {months.map((m) => <option key={m} value={m}>{monthName(m)}</option>)}
          </select>
        </label>
        <button className={styles.quiet}>Show</button>
      </form>
      {tenants.length === 0 ? <p className={styles.empty}>Nothing was measured in this month.</p> : (
        <>
          <div className={styles.wide} tabIndex={0} role="region" aria-label={`Usage in ${monthName(month)}`}>
            <table>
              <thead>
                <tr><th scope="col">Organization</th><th scope="col" data-text>Plan</th><th scope="col">Stored, average</th><th scope="col">Stored, most</th><th scope="col">People, most</th><th scope="col">Days measured</th></tr>
              </thead>
              <tbody>
                {tenants.map((t) => (
                  <tr key={t.tenant_id}>
                    <th scope="row"><Link href={`/platform/tenants/${t.tenant_id}`}>{t.name}</Link></th>
                    <td data-text>{t.plans.join(", ") || "None"}</td>
                    <td>{size(t.stored_average)}</td><td>{size(t.stored_most)}</td><td>{t.people_most.toLocaleString("en")}</td><td>{t.days}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {next_cursor && <Link className={styles.next} href={`/platform/usage?${new URLSearchParams({ month, cursor: next_cursor })}`}>More organizations</Link>}
          <div className={styles.section}>
            <p className={`${styles.intro} ${styles.before}`}>The table has every day of {monthName(month)} for all organizations, with the customer numbers.</p>
            <Export key={month} path={`/platform/usage/export?month=${month}`} done="Exported. This was written into the log." />
          </div>
        </>
      )}
    </>
  );
}
