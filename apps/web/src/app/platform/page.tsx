import type { Metadata } from "next";
import { redirect } from "next/navigation";
import { currentOperator } from "@/lib/operator";
import styles from "../page.module.css";

export const metadata: Metadata = { title: "Platform administration" };

const problems = new Map([
  ["expired", "The sign-in took too long or was interrupted. Please try again."],
  ["no_account", "This account may not run the platform."],
  ["unavailable", "Sign-in is not available right now. Please try again in a few minutes."],
]);

type Props = { searchParams: Promise<{ sign_in?: string | string[] }> };

/** The door for the people who run the platform. */
export default async function Platform({ searchParams }: Props) {
  const [operator, { sign_in: reason }] = await Promise.all([currentOperator(), searchParams]);
  if (operator !== null && operator !== "unavailable") {
    redirect("/platform/overview");
  }
  const problem = operator === "unavailable" ? "The administration does not work right now. The organizations are not affected by this. Please try again in a few minutes." : problems.get(String(reason));
  return (
    <main className={styles.page}>
      <p className={styles.product}>Corporate DMS</p>
      <section className={styles.section}>
        <h1 className={styles.title}>Platform administration</h1>
        <p className={styles.detail}>For the people who run this system. To open your documents, use the address of your organization.</p>
        {problem && <p role="alert" className={styles.problem}>{problem}</p>}
        {/* Not a <Link>: the API answers, and it must not be called in advance. */}
        {operator === null && <a className={styles.primary} href="/api/v1/auth/login">Sign in</a>}
      </section>
    </main>
  );
}
