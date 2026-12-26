"use client";

import { useState } from "react";
import { allows, type Limits, type Plan } from "@/lib/platform";
import { FormField, Hint, Input, Select } from "./ui/field";

/** Fields for what an organization can have. */
export function LimitFields({ now }: { now?: Partial<Record<keyof Limits, number | null>> }) {
  return (
    <>
      <FormField>
        Storage in GB
        <Input type="number" name="quota_gb" data-as="number" required min={0} max={1048576} step={1} defaultValue={now?.quota_gb ?? 10} />
      </FormField>
      <FormField>
        Largest file in MB
        <Input type="number" name="max_file_mb" data-as="number" required min={1} max={1024} step={1} defaultValue={now?.max_file_mb ?? 1024} />
      </FormField>
      <FormField>
        Most people
        <Input type="number" name="most_people" data-as="number" min={1} max={1000000} step={1} defaultValue={now?.most_people ?? ""} placeholder="No limit" />
      </FormField>
    </>
  );
}

/** A plan for a new organization, or limits of its own. */
export function PlanOrLimits({ plans }: { plans: Plan[] }) {
  const [plan, setPlan] = useState("");
  const chosen = plans.find((p) => p.id === plan);
  return (
    <>
      {plans.length > 0 && (
        <FormField>
          Plan
          <Select name="plan_id" value={plan} onChange={({ target }) => setPlan(target.value)}>
            <option value="">No plan, limits of its own</option>
            {plans.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
          </Select>
          {chosen && <Hint as="span">{allows(chosen)}</Hint>}
        </FormField>
      )}
      {!chosen && <LimitFields />}
    </>
  );
}
