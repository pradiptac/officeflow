import type { Metadata } from "next";
import Link from "next/link";
import { ApiForm } from "@/components/api-form";
import { permissionName, RoleFields } from "@/components/role-fields";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import type { Role } from "@/lib/types";

export const metadata: Metadata = { title: "Roles" };

export type Roles = { roles: Role[]; available_permissions: string[] };

export default async function RolesPage() {
  const { may } = await signedIn();
  if (!may("roles.manage")) {
    return (
      <>
        <h1>Roles</h1>
        <p className={styles.intro}>You do not have permission to see roles. Ask an administrator if you need it.</p>
      </>
    );
  }
  const { roles, available_permissions } = await load<Roles>("/roles");
  return (
    <>
      <h1>Roles</h1>
      <p className={styles.intro}>A role is a set of permissions. Open one to see who has it and to give it to people or groups.</p>
      <ul className={`${styles.list} ${styles.section}`}>
        {roles.map((role) => (
          <li key={role.id} className={styles.row}>
            <span className={styles.what}>
              <Link href={`/roles/${role.id}`}>{role.name}</Link>
              <small>{role.administrator ? "Every permission, built in" : role.permissions.map(permissionName).join(". ")}</small>
            </span>
          </li>
        ))}
      </ul>
      <section className={styles.section}>
        <h2>Add a role</h2>
        <ApiForm method="POST" path="/roles" submit="Add role" done="Role added.">
          <RoleFields available={available_permissions} />
        </ApiForm>
      </section>
    </>
  );
}
