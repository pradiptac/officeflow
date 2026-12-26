import type { Metadata } from "next";
import Link from "next/link";
import { ApiForm } from "@/components/api-form";
import { PlanOrLimits } from "@/components/limits";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import type { Plan } from "@/lib/platform";

export const metadata: Metadata = { title: "New organization" };

export default async function NewTenant() {
  const { plans } = await load<{ plans: Plan[] }>("/platform/plans");
  return (
    <>
      <Link href="/platform/tenants" className={styles.back}>All organizations</Link>
      <h1>New organization</h1>
      <p className={`${styles.intro} ${styles.before}`}>It gets its own address, sign-in page and file storage. Then the first administrator receives an invitation by email and adds everybody else.</p>
      <ApiForm method="POST" path="/platform/tenants" submit="Create organization" done="Ordered." keep follow="/platform/tenants">
        <label className={styles.field}>
          Name of the organization
          <input name="name" data-as="text" required maxLength={200} />
        </label>
        <label className={styles.field}>
          Short name
          <input name="slug" data-as="text" required maxLength={63} pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?" title="Small letters, digits and hyphens, no hyphen at the beginning or end" autoCapitalize="none" autoComplete="off" spellCheck={false} />
          <span className={styles.hint}>The first part of its address: small letters, digits and hyphens. It can never be changed.</span>
        </label>
        <label className={styles.field}>
          Email address of the first administrator
          <input type="email" name="admin_email" data-as="text" required maxLength={254} autoComplete="off" />
          <span className={styles.hint}>This person can do everything in the organization. Check the address twice.</span>
        </label>
        <PlanOrLimits plans={plans.filter((p) => p.offered)} />
      </ApiForm>
    </>
  );
}
