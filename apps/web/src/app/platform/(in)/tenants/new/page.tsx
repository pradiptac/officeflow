import type { Metadata } from "next";
import { ApiForm } from "@/components/api-form";
import { PlanOrLimits } from "@/components/limits";
import { Back, Intro } from "@/components/ui/text";
import { FormField, Hint, Input } from "@/components/ui/field";
import { load } from "@/lib/api";
import type { Plan } from "@/lib/platform";

export const metadata: Metadata = { title: "New organization" };

export default async function NewTenant() {
  const { plans } = await load<{ plans: Plan[] }>("/platform/plans");
  return (
    <>
      <Back href="/platform/tenants">All organizations</Back>
      <h1>New organization</h1>
      <Intro className="mb-4">It gets its own address, sign-in page and file storage. Then the first administrator receives an invitation by email and adds everybody else.</Intro>
      <ApiForm method="POST" path="/platform/tenants" submit="Create organization" done="Ordered." keep follow="/platform/tenants">
        <FormField>
          Name of the organization
          <Input name="name" data-as="text" required maxLength={200} />
        </FormField>
        <FormField>
          Short name
          <Input name="slug" data-as="text" required maxLength={63} pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?" title="Small letters, digits and hyphens, no hyphen at the beginning or end" autoCapitalize="none" autoComplete="off" spellCheck={false} />
          <Hint as="span">The first part of its address: small letters, digits and hyphens. It can never be changed.</Hint>
        </FormField>
        <FormField>
          Email address of the first administrator
          <Input type="email" name="admin_email" data-as="text" required maxLength={254} autoComplete="off" />
          <Hint as="span">This person can do everything in the organization. Check the address twice.</Hint>
        </FormField>
        <PlanOrLimits plans={plans.filter((p) => p.offered)} />
      </ApiForm>
    </>
  );
}
