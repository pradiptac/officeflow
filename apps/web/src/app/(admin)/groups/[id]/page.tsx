import Link from "next/link";
import { ApiButton, ApiForm } from "@/components/api-form";
import { PersonField } from "@/components/person-field";
import styles from "@/components/ui.module.css";
import { load, loadAll } from "@/lib/api";
import { signedIn } from "@/lib/me";
import type { Group, User } from "@/lib/types";

export default async function GroupPage({ params }: { params: Promise<{ id: string }> }) {
  const id = encodeURIComponent((await params).id);
  const [{ may }, group, members] = await Promise.all([
    signedIn(),
    load<Group>(`/groups/${id}`),
    loadAll<"users", User>(`/users?group=${id}`, "users"),
  ]);
  const manage = may("groups.manage");
  const path = `/groups/${id}`;
  return (
    <>
      <Link href="/groups" className={styles.back}>All groups</Link>
      <h1>{group.name}</h1>

      <section className={styles.section}>
        <h2>Members</h2>
        {members.length === 0 ? (
          <p className={styles.empty}>Nobody belongs to this group yet.</p>
        ) : (
          <ul className={styles.list}>
            {members.map((user) => {
              const name = user.name || user.email;
              return (
                <li key={user.id} className={styles.row}>
                  <span className={styles.what}>{name}{user.name && <small>{user.email}</small>}</span>
                  {user.status === "disabled" && <span className={styles.mark} data-tone="bad">Disabled</span>}
                  {manage && <ApiButton method="DELETE" path={`${path}/members/${user.id}`} label="Remove" about={name} question={`Remove ${name} from ${group.name}?`} />}
                </li>
              );
            })}
          </ul>
        )}
      </section>

      {manage && (
        <>
          <section className={styles.section}>
            <h2>Add a member</h2>
            <ApiForm method="POST" path={`${path}/members`} submit="Add member" done="Member added.">
              <PersonField />
            </ApiForm>
          </section>
          <section className={styles.section}>
            <h2>Rename</h2>
            <ApiForm method="PATCH" path={path} submit="Save name" done="Name saved." keep inline>
              <label className={styles.field}>
                Name
                <input name="name" defaultValue={group.name} required maxLength={200} autoComplete="off" />
              </label>
            </ApiForm>
          </section>
          <section className={styles.section}>
            <h2>Delete</h2>
            <p className={styles.intro}>The people stay. A group that has a role must lose it first.</p>
            <div className={styles.actions}>
              <ApiButton method="DELETE" path={path} label="Delete group" about={group.name} question={`Delete ${group.name}?`} goTo="/groups" />
            </div>
          </section>
        </>
      )}
    </>
  );
}
