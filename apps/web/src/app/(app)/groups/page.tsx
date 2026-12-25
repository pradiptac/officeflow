import type { Metadata } from "next";
import Link from "next/link";
import { ApiForm } from "@/components/api-form";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import type { Group, Page } from "@/lib/types";

export const metadata: Metadata = { title: "Groups" };

export default async function Groups({ searchParams }: { searchParams: Promise<{ cursor?: string | string[] }> }) {
  const query = new URLSearchParams({ cursor: String((await searchParams).cursor ?? "") });
  const [{ may }, { groups, next_cursor }] = await Promise.all([signedIn(), load<Page<"groups", Group>>(`/groups?${query}`)]);
  const manage = may("groups.manage");
  return (
    <>
      <h1>Groups</h1>
      <p className={styles.intro}>People from different departments who work together or need the same permissions.</p>

      <section className={styles.section} aria-label="All groups">
        {groups.length === 0 ? (
          <p className={styles.empty}>There are no groups yet.{manage && " Add the first one below."}</p>
        ) : (
          <ul className={styles.list}>
            {groups.map((g) => (
              <li key={g.id} className={styles.row}>
                <Link className={styles.what} href={`/groups/${g.id}`}>{g.name}</Link>
                <span>{g.members === 1 ? "1 member" : `${g.members} members`}</span>
              </li>
            ))}
          </ul>
        )}
        {next_cursor && <Link className={styles.next} href={`/groups?${new URLSearchParams({ cursor: next_cursor })}`}>Next page</Link>}
      </section>

      {manage && (
        <section className={styles.section}>
          <h2>Add a group</h2>
          <ApiForm method="POST" path="/groups" submit="Add group" done="Group added." inline>
            <label className={styles.field}>
              Name
              <input name="name" required maxLength={200} autoComplete="off" />
            </label>
          </ApiForm>
        </section>
      )}
    </>
  );
}
