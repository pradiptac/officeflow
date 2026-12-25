import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { ApiButton, ApiForm } from "@/components/api-form";
import { GrantFields } from "@/components/grant-fields";
import { LocalDate } from "@/components/local-date";
import { RoleFields } from "@/components/role-fields";
import styles from "@/components/ui.module.css";
import { load, loadAll } from "@/lib/api";
import { signedIn } from "@/lib/me";
import { inTreeOrder } from "@/lib/tree";
import type { Department, Grant, Group } from "@/lib/types";
import type { Roles } from "../page";

export default async function RolePage({ params }: { params: Promise<{ id: string }> }) {
  const id = encodeURIComponent((await params).id);
  if (!(await signedIn()).may("roles.manage")) {
    redirect("/roles");
  }
  const { roles, available_permissions } = await load<Roles>("/roles");
  const role = roles.find((r) => r.id === id);
  if (!role) {
    notFound();
  }
  const [grants, groups, { departments }] = await Promise.all([
    loadAll<"grants", Grant>(`/role-grants?role=${id}`, "grants"),
    loadAll<"groups", Group>("/groups", "groups"),
    load<{ departments: Department[] }>("/departments"),
  ]);
  const path = `/roles/${id}`;
  return (
    <>
      <Link href="/roles" className={styles.back}>All roles</Link>
      <h1>{role.name}</h1>
      {role.administrator && <p className={styles.intro}>Built in. It has every permission and cannot be changed.</p>}

      <section className={styles.section}>
        <h2>Who has it</h2>
        {grants.length === 0 ? (
          <p className={styles.empty}>Nobody has this role yet.</p>
        ) : (
          <ul className={styles.list}>
            {grants.map((g) => {
              const name = g.user_name ?? `Group ${g.group_name}`;
              return (
                <li key={g.id} className={styles.row}>
                  <span className={styles.what}>
                    {name}
                    <small>
                      {g.department_name ? `${g.department_name} and below` : "Everywhere"}
                      {g.expires_at && <>, until <LocalDate value={g.expires_at} /></>}
                    </small>
                  </span>
                  {g.effect === "deny" && <span className={styles.mark} data-tone="bad">Forbidden</span>}
                  <ApiButton
                    method="DELETE"
                    path={`/role-grants/${g.id}`}
                    label={g.effect === "deny" ? "Stop forbidding" : "Take back"}
                    about={name}
                    question={g.effect === "deny" ? `Stop forbidding ${role.name} for ${name}?` : `Take ${role.name} back from ${name}?`}
                  />
                </li>
              );
            })}
          </ul>
        )}
      </section>

      <section className={styles.section}>
        <h2>Give this role</h2>
        <ApiForm method="POST" path="/role-grants" fixed={{ role_id: id }} submit="Give role" done="Role given.">
          <GrantFields groups={groups} departments={inTreeOrder(departments).map(({ id, path }) => ({ id, path }))} />
        </ApiForm>
      </section>

      {!role.administrator && (
        <>
          <section className={styles.section}>
            <h2>Change this role</h2>
            <ApiForm method="PUT" path={path} submit="Save role" done="Role saved." keep>
              <RoleFields role={role} available={available_permissions} />
            </ApiForm>
          </section>
          <section className={styles.section}>
            <h2>Delete</h2>
            <p className={styles.intro}>Only possible when nobody has it any more.</p>
            <div className={styles.actions}>
              <ApiButton method="DELETE" path={path} label="Delete role" about={role.name} question={`Delete ${role.name}?`} goTo="/roles" />
            </div>
          </section>
        </>
      )}
    </>
  );
}
