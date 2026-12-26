"use client";

import { useState } from "react";
import { allows, type Limits, type Plan } from "@/lib/platform";
import styles from "./ui.module.css";

/** Fields for what an organization can have. */
export function LimitFields({ now }: { now?: Partial<Record<keyof Limits, number | null>> }) {
  return (
    <>
      <label className={styles.field}>
        Storage in GB
        <input type="number" name="quota_gb" data-as="number" required min={0} max={1048576} step={1} defaultValue={now?.quota_gb ?? 10} />
      </label>
      <label className={styles.field}>
        Largest file in MB
        <input type="number" name="max_file_mb" data-as="number" required min={1} max={1024} step={1} defaultValue={now?.max_file_mb ?? 1024} />
      </label>
      <label className={styles.field}>
        Most people
        <input type="number" name="most_people" data-as="number" min={1} max={1000000} step={1} defaultValue={now?.most_people ?? ""} placeholder="No limit" />
      </label>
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
        <label className={styles.field}>
          Plan
          <select name="plan_id" value={plan} onChange={({ target }) => setPlan(target.value)}>
            <option value="">No plan, limits of its own</option>
            {plans.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
          </select>
          {chosen && <span className={styles.hint}>{allows(chosen)}</span>}
        </label>
      )}
      {!chosen && <LimitFields />}
    </>
  );
}
