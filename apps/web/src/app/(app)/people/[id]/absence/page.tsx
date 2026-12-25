import type { Metadata } from "next";
import Link from "next/link";
import { redirect } from "next/navigation";
import { AbsenceForm } from "@/components/absence";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import type { Absence, Named } from "@/lib/types";

export const metadata: Metadata = { title: "Absence" };

export default async function AbsencePage({ params }: { params: Promise<{ id: string }> }) {
  if (!(await signedIn()).may("workflows.manage")) {
    redirect("/tasks"); // there is their own
  }
  const { user, absence } = await load<{ user: Named; absence: Absence | null }>(`/users/${encodeURIComponent((await params).id)}/absence`);
  return (
    <>
      <Link href="/people" className={styles.back}>All people</Link>
      <h1>Absence of {user.name}</h1>
      <AbsenceForm user={user.id} name={user.name} absence={absence} />
    </>
  );
}
