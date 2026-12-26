import type { Metadata } from "next";
import Link from "next/link";
import { Empty, Intro, Next, PageHead } from "@/components/ui/text";
import { Button, buttonVariants } from "@/components/ui/button";
import { FormField, Input, Select, inline } from "@/components/ui/field";
import { Item, ItemContent, ItemList, ItemMeta } from "@/components/ui/item";
import { Badge } from "@/components/ui/badge";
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
      <PageHead>
        <h1>Organizations</h1>
        <Link className={buttonVariants()} href="/platform/tenants/new">New organization</Link>
      </PageHead>
      {plan ? <Intro>Only those with one plan. <Link href="/platform/tenants">Show all</Link></Intro> : <Intro>Everybody who uses this system. You see how much they store, never what.</Intro>}
      <form className={`${inline} mt-3`} role="search">
        {plan && <input type="hidden" name="plan" value={plan} />}
        <FormField>
          Name
          <Input type="search" name="q" maxLength={200} defaultValue={q} />
        </FormField>
        <FormField>
          State
          <Select name="status" defaultValue={status}>
            <option value="">All</option>
            {Object.entries(statuses).map(([value, name]) => <option key={value} value={value}>{name}</option>)}
          </Select>
        </FormField>
        <Button>Search</Button>
      </form>
      {tenants.length === 0 ? (
        <Empty>{q || status || plan || cursor ? "No organization fits." : "There is no organization yet."}</Empty>
      ) : (
        <ItemList className="mt-3">
          {tenants.map((t) => <Row key={t.id} tenant={t} />)}
        </ItemList>
      )}
      {next_cursor && <Next href={`/platform/tenants?${new URLSearchParams({ q, status, plan, cursor: next_cursor })}`}>More organizations</Next>}
    </>
  );
}

function Row({ tenant: t }: { tenant: Tenant }) {
  return (
    <Item>
      <ItemContent>
        <Link href={`/platform/tenants/${t.id}`}>{t.name}</Link>
        <small>{t.address.replace(/^https?:\/\//, "")}</small>
        {t.subscription && <small>Plan: {t.subscription.plan_name}</small>}
      </ItemContent>
      {t.status !== "active" && <Badge tone={t.status === "suspended" ? "bad" : "info"}>{statuses[t.status]}</Badge>}
      {share(t) >= 0.9 && <Badge tone="bad">Almost full</Badge>}
      <ItemMeta>{!t.connected || t.quota_gb === null ? "No file storage yet" : `${size(t.stored)} of ${t.quota_gb.toLocaleString("en")} GB`}</ItemMeta>
    </Item>
  );
}
