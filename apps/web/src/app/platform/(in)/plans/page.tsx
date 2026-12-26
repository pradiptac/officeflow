import type { Metadata } from "next";
import Link from "next/link";
import { ApiForm } from "@/components/api-form";
import { LimitFields } from "@/components/limits";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { allows, type Plan } from "@/lib/platform";

export const metadata: Metadata = { title: "Plans" };

export default async function Plans() {
  const { plans } = await load<{ plans: Plan[] }>("/platform/plans");
  return (
    <>
      <h1>Plans</h1>
      <p className={styles.intro}>Limits with a name, for several organizations. Prices and invoices are not part of this system.</p>
      {plans.length === 0 ? <p className={styles.empty}>There is no plan yet.</p> : (
        <ul className={`${styles.list} ${styles.after}`}>
          {plans.map((p) => (
            <li key={p.id} className={styles.row}>
              <span className={styles.what}>
                <Link href={`/platform/plans/${p.id}`}>{p.name}</Link>
                <small>{allows(p)}</small>
              </span>
              {!p.offered && <span className={styles.mark}>Not offered any more</span>}
              {p.tenants === 0 ? <span>Nobody has it</span> : <Link href={`/platform/tenants?plan=${p.id}`} aria-label={`Who has the plan ${p.name}`}>{p.tenants === 1 ? "1 organization" : `${p.tenants.toLocaleString("en")} organizations`}</Link>}
            </li>
          ))}
        </ul>
      )}
      <section className={styles.section}>
        <h2>New plan</h2>
        <ApiForm method="POST" path="/platform/plans" submit="Add plan" done="Added.">
          <label className={styles.field}>
            Name of the plan
            <input name="name" data-as="text" required maxLength={100} autoComplete="off" />
          </label>
          <LimitFields />
        </ApiForm>
      </section>
    </>
  );
}
