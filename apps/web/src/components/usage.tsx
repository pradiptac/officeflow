import Link from "next/link";
import { load } from "@/lib/api";
import type { UsedDay } from "@/lib/platform";
import styles from "./ui.module.css";
import { UsageChart } from "./usage-chart";

const spans = [{ days: 30, name: "30 days" }, { days: 90, name: "90 days" }, { days: 365, name: "1 year" }];

/** How much was stored on each day, of one organization or of all. */
export async function Usage({ tenant, wanted, path }: { tenant?: string; wanted: unknown; path: string }) {
  const span = spans.find((s) => String(s.days) === wanted)?.days ?? 90;
  const { days } = await load<{ days: UsedDay[] }>(`/platform/usage/days?${new URLSearchParams({ days: String(span), ...(tenant && { tenant }) })}`);
  return (
    <section className={styles.section} aria-labelledby="usage">
      <h2 id="usage">Storage by day</h2>
      <ul className={styles.spans} aria-label="Time">
        {spans.map((s) => <li key={s.days}><Link href={`${path}?days=${s.days}`} scroll={false} aria-current={s.days === span ? "true" : undefined}>{s.name}</Link></li>)}
      </ul>
      <UsageChart key={span} days={days} span={span} today={new Date().toISOString().slice(0, 10)} />
    </section>
  );
}
