import type { Metadata } from "next";
import Link from "next/link";
import { ApiForm } from "@/components/api-form";
import { LimitFields } from "@/components/limits";
import { Empty, Intro } from "@/components/ui/text";
import { Item, ItemContent, ItemList } from "@/components/ui/item";
import { Badge } from "@/components/ui/badge";
import { Section } from "@/components/ui/section";
import { FormField, Input } from "@/components/ui/field";
import { load } from "@/lib/api";
import { allows, type Plan } from "@/lib/platform";

export const metadata: Metadata = { title: "Plans" };

export default async function Plans() {
  const { plans } = await load<{ plans: Plan[] }>("/platform/plans");
  return (
    <>
      <h1>Plans</h1>
      <Intro>Limits with a name, for several organizations. Prices and invoices are not part of this system.</Intro>
      {plans.length === 0 ? <Empty>There is no plan yet.</Empty> : (
        <ItemList className="mt-3">
          {plans.map((p) => (
            <Item key={p.id}>
              <ItemContent>
                <Link href={`/platform/plans/${p.id}`}>{p.name}</Link>
                <small>{allows(p)}</small>
              </ItemContent>
              {!p.offered && <Badge>Not offered any more</Badge>}
              {p.tenants === 0 ? <span>Nobody has it</span> : <Link href={`/platform/tenants?plan=${p.id}`} aria-label={`Who has the plan ${p.name}`}>{p.tenants === 1 ? "1 organization" : `${p.tenants.toLocaleString("en")} organizations`}</Link>}
            </Item>
          ))}
        </ItemList>
      )}
      <Section title="New plan">
        <ApiForm method="POST" path="/platform/plans" submit="Add plan" done="Added.">
          <FormField>
            Name of the plan
            <Input name="name" data-as="text" required maxLength={100} autoComplete="off" />
          </FormField>
          <LimitFields />
        </ApiForm>
      </Section>
    </>
  );
}
