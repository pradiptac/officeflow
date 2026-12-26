import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { ApiForm } from "@/components/api-form";
import { LimitFields } from "@/components/limits";
import { Back, Intro } from "@/components/ui/text";
import { Check, Checkbox, FormField, Input } from "@/components/ui/field";
import { load } from "@/lib/api";
import type { Plan } from "@/lib/platform";

export const metadata: Metadata = { title: "Plan" };

export default async function PlanPage({ params }: { params: Promise<{ id: string }> }) {
  const [{ id }, { plans }] = await Promise.all([params, load<{ plans: Plan[] }>("/platform/plans")]);
  const plan = plans.find((p) => p.id === id);
  if (!plan) {
    notFound();
  }
  const own = plan.tenants - plan.follow;
  return (
    <>
      <Back href="/platform/plans">All plans</Back>
      <h1>{plan.name}</h1>
      <Intro className="mb-4">
        {plan.follow === 0 ? "No organization follows this plan at the moment." : `${plan.follow === 1 ? "1 organization follows" : `${plan.follow.toLocaleString("en")} organizations follow`} this plan and will have the new limits at once. Less than somebody has already deletes nothing.`}
        {own > 0 && ` ${own === 1 ? "1 other has" : `${own.toLocaleString("en")} others have`} limits of their own, which stay.`}
      </Intro>
      <ApiForm key={JSON.stringify(plan)} method="PUT" path={`/platform/plans/${plan.id}`} submit="Save plan" done="Saved." keep>
        <FormField>
          Name of the plan
          <Input name="name" data-as="text" required maxLength={100} defaultValue={plan.name} autoComplete="off" />
        </FormField>
        <LimitFields now={plan} />
        <Check>
          <Checkbox name="offered" defaultChecked={plan.offered} />
          Other organizations can get this plan
        </Check>
      </ApiForm>
    </>
  );
}
