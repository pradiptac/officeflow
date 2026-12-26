import type { Metadata } from "next";
import Link from "next/link";
import { ApiButton, ApiForm } from "@/components/api-form";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import type { Page, User } from "@/lib/types";

export const metadata: Metadata = { title: "People" };

type Props = { searchParams: Promise<{ q?: string | string[]; cursor?: string | string[] }> };

export default async function People({ searchParams }: Props) {
  const params = await searchParams;
  const query = new URLSearchParams({ q: String(params.q ?? ""), cursor: String(params.cursor ?? "") });
  const [{ me, may }, { users, next_cursor }] = await Promise.all([signedIn(), load<Page<"users", User>>(`/users?${query}`)]);
  const q = query.get("q") ?? "";
  const manage = may("users.manage");
  const places = manage ? await load<{ people: number; most_people: number | null }>("/users/count") : null;
  return (
    <>
      <h1>People</h1>
      <p className={styles.intro}>Everyone with an account at {me.tenant.name}.</p>

      {manage && (
        <section className={styles.section}>
          <h2>Invite a person</h2>
          {places?.most_people != null && <p className={`${styles.intro} ${styles.before}`}>{places.people.toLocaleString("en")} of {places.most_people.toLocaleString("en")} places are taken. Disabled people need none. The operator of this system can change the number.</p>}
          <ApiForm method="POST" path="/users/invitations" submit="Send invitation" done="Invitation sent. The link in it works for three days." inline>
            <label className={styles.field}>
              Email address
              <input type="email" name="email" required maxLength={254} autoComplete="off" />
            </label>
          </ApiForm>
        </section>
      )}

      <section className={styles.section} aria-labelledby="all">
        <h2 id="all">{q ? `Matches for “${q}”` : "All people"}</h2>
        <form className={styles.inlineForm} role="search">
          <label className={styles.field}>
            Name or email address
            <input type="search" name="q" defaultValue={q} />
          </label>
          <button className={styles.quiet}>Search</button>
        </form>
        {users.length === 0 ? (
          <p className={styles.empty}>Nobody matches. Check the spelling, or search for a part of the name.</p>
        ) : (
          <ul className={styles.list}>
            {users.map((user) => <Person key={user.id} user={user} manage={manage && user.id !== me.user.id} absence={may("workflows.manage") && user.status !== "disabled"} />)}
          </ul>
        )}
        {next_cursor && <Link className={styles.next} href={`/people?${new URLSearchParams({ q, cursor: next_cursor })}`}>Next page</Link>}
      </section>
    </>
  );
}

function Person({ user, manage, absence }: { user: User; manage: boolean; absence: boolean }) {
  const name = user.name || user.email;
  const path = `/users/${user.id}`;
  return (
    <li className={styles.row}>
      <span className={styles.what}>
        {name}
        {user.name && <small>{user.email}</small>}
      </span>
      {user.status === "invited" && <span className={styles.mark}>Invited</span>}
      {user.status === "disabled" && <span className={styles.mark} data-tone="bad">Disabled</span>}
      {absence && <Link href={`/people/${user.id}/absence`} aria-label={`Absence of ${name}`}>Absence</Link>}
      {manage && (user.status === "disabled" ? (
        <ApiButton method="PATCH" path={path} body={{ status: "active" }} label="Enable" about={name} />
      ) : (
        <ApiButton
          method="PATCH"
          path={path}
          body={{ status: "disabled" }}
          label="Disable"
          about={name}
          question={`Disable ${name}?`}
          detail="They are signed out at once and cannot sign in again until somebody enables them. Nothing is deleted."
        />
      ))}
    </li>
  );
}
