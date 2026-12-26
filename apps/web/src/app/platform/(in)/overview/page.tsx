import type { Metadata } from "next";
import Link from "next/link";
import { Hint } from "@/components/ui/field";
import { Empty, Figures } from "@/components/ui/text";
import { Section } from "@/components/ui/section";
import { Item, ItemContent, ItemList } from "@/components/ui/item";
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
      <Figures>
        <div><dt>Active organizations</dt><dd>{o.active.toLocaleString("en")}</dd></div>
        {o.provisioning > 0 && <div><dt>Being set up</dt><dd>{o.provisioning.toLocaleString("en")}</dd></div>}
        {o.suspended > 0 && <div><dt>Suspended</dt><dd><Link href="/platform/tenants?status=suspended">{o.suspended.toLocaleString("en")}</Link></dd></div>}
        <div><dt>People</dt><dd>{o.people.toLocaleString("en")}</dd></div>
        <div><dt>Stored</dt><dd>{size(o.stored)}</dd></div>
        <div><dt>Storage promised to all together</dt><dd>{size(o.quota_gb * 2 ** 30)}</dd></div>
      </Figures>

      <Section title="What needs attention">
        {calm ? <Empty>Nothing at the moment.</Empty> : (
          <ItemList>
            {o.programs_down > 0 && <Item><ItemContent>{o.programs_down === 1 ? "1 program does not work as it should" : `${o.programs_down} programs do not work as they should`}</ItemContent><Link href="/platform/health">Health</Link></Item>}
            {o.backups_late && <Item><ItemContent>There is no fresh backup</ItemContent><Link href="/platform/health">Health</Link></Item>}
            {o.warnings > 0 && <Item><ItemContent>{o.warnings === 1 ? "1 warning about the platform" : `${o.warnings} warnings about the platform`}</ItemContent><Link href="/platform/health">Health</Link></Item>}
            {o.problems > 0 && <Item><ItemContent>{o.problems === 1 ? "1 problem in an organization" : `${o.problems.toLocaleString("en")} problems in organizations`}</ItemContent><Link href="/platform/health">Health</Link></Item>}
            {o.notices.map((n) => (
              <Item key={`${n.tenant_id} ${n.kind}`}>
                <ItemContent>
                  <Link href={`/platform/tenants/${n.tenant_id}`}>{n.tenant_name}</Link>
                  <small>{notice(n)}</small>
                </ItemContent>
              </Item>
            ))}
          </ItemList>
        )}
        {o.notices_total > o.notices.length && <Hint className="mt-4">These are the most important {o.notices.length} of {o.notices_total.toLocaleString("en")}.</Hint>}
      </Section>

      <Usage wanted={days} path="/platform/overview" />
    </>
  );
}
