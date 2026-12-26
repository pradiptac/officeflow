import type { Metadata } from "next";
import Link from "next/link";
import styles from "@/components/ui.module.css";
import { Usage } from "@/components/usage";
import { load } from "@/lib/api";
import { notice, type Overview } from "@/lib/platform";
import { size } from "@/lib/storage";

export const metadata: Metadata = { title: "Overview" };

type Props = { searchParams: Promise<{ days?: string | string[] }> };

export default async function OverviewPage({ searchParams }: Props) {
  const [o, { days }] = await Promise.all([load<Overview>("/platform/overview"), searchParams]);
  const calm = o.notices_total === 0 && o.problems === 0 && o.programs_down === 0 && !o.backups_late && o.warnings === 0;
  return (
    <>
      <h1>Overview</h1>
      <dl className={styles.facts}>
        <div><dt>Active organizations</dt><dd>{o.active.toLocaleString("en")}</dd></div>
        {o.provisioning > 0 && <div><dt>Being set up</dt><dd>{o.provisioning.toLocaleString("en")}</dd></div>}
        {o.suspended > 0 && <div><dt>Suspended</dt><dd><Link href="/platform/tenants?status=suspended">{o.suspended.toLocaleString("en")}</Link></dd></div>}
        <div><dt>People</dt><dd>{o.people.toLocaleString("en")}</dd></div>
        <div><dt>Stored</dt><dd>{size(o.stored)}</dd></div>
        <div><dt>Storage promised to all together</dt><dd>{size(o.quota_gb * 2 ** 30)}</dd></div>
      </dl>

      <section className={styles.section}>
        <h2>What needs attention</h2>
        {calm ? <p className={styles.empty}>Nothing at the moment.</p> : (
          <ul className={styles.list}>
            {o.programs_down > 0 && <li className={styles.row}><span className={styles.what}>{o.programs_down === 1 ? "1 program does not work as it should" : `${o.programs_down} programs do not work as they should`}</span><Link href="/platform/health">Health</Link></li>}
            {o.backups_late && <li className={styles.row}><span className={styles.what}>There is no fresh backup</span><Link href="/platform/health">Health</Link></li>}
            {o.warnings > 0 && <li className={styles.row}><span className={styles.what}>{o.warnings === 1 ? "1 warning about the platform" : `${o.warnings} warnings about the platform`}</span><Link href="/platform/health">Health</Link></li>}
            {o.problems > 0 && <li className={styles.row}><span className={styles.what}>{o.problems === 1 ? "1 problem in an organization" : `${o.problems.toLocaleString("en")} problems in organizations`}</span><Link href="/platform/health">Health</Link></li>}
            {o.notices.map((n) => (
              <li key={`${n.tenant_id} ${n.kind}`} className={styles.row}>
                <span className={styles.what}>
                  <Link href={`/platform/tenants/${n.tenant_id}`}>{n.tenant_name}</Link>
                  <small>{notice(n)}</small>
                </span>
              </li>
            ))}
          </ul>
        )}
        {o.notices_total > o.notices.length && <p className={styles.empty}>These are the most important {o.notices.length} of {o.notices_total.toLocaleString("en")}.</p>}
      </section>

      <Usage wanted={days} path="/platform/overview" />
    </>
  );
}
