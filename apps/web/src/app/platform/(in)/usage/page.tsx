import type { Metadata } from "next";
import Link from "next/link";
import { Export } from "@/components/export";
import styles from "@/components/ui.module.css";
import { Empty, Intro, Next } from "@/components/ui/text";
import { FormField, Select, inline } from "@/components/ui/field";
import { Button } from "@/components/ui/button";
import { load } from "@/lib/api";
import { lastMonths, monthName, type UsedMonth } from "@/lib/platform";
import { size } from "@/lib/storage";
import type { Page } from "@/lib/types";
import { Section } from "@/components/ui/section";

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
      <Intro>What each organization has used in a month, for your invoices. Of each day the highest value counts; disabled people do not.</Intro>
      <form className={`${inline} mt-3`}>
        <FormField>
          Month
          <Select key={month} name="month" defaultValue={month}>
            {months.map((m) => <option key={m} value={m}>{monthName(m)}</option>)}
          </Select>
        </FormField>
        <Button variant="outline">Show</Button>
      </form>
      {tenants.length === 0 ? <Empty>Nothing was measured in this month.</Empty> : (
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
          {next_cursor && <Next href={`/platform/usage?${new URLSearchParams({ month, cursor: next_cursor })}`}>More organizations</Next>}
          <Section title="Export">
            <Intro className="mb-4">The table has every day of {monthName(month)} for all organizations, with the customer numbers.</Intro>
            <Export key={month} path={`/platform/usage/export?month=${month}`} done="Exported. This was written into the log." />
          </Section>
        </>
      )}
    </>
  );
}
