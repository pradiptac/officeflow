import type { Metadata } from "next";
import Link from "next/link";
import { ApiForm } from "@/components/api-form";
import { permissionName, RoleFields } from "@/components/role-fields";
import { Intro } from "@/components/ui/text";
import { Item, ItemContent, ItemList } from "@/components/ui/item";
import { Section } from "@/components/ui/section";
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
        <Intro>You do not have permission to see roles. Ask an administrator if you need it.</Intro>
      </>
    );
  }
  const { roles, available_permissions } = await load<Roles>("/roles");
  return (
    <>
      <h1>Roles</h1>
      <Intro>A role is a set of permissions. Open one to see who has it and to give it to people or groups.</Intro>
      <ItemList className="mt-6">
        {roles.map((role) => (
          <Item key={role.id}>
            <ItemContent>
              <Link href={`/roles/${role.id}`}>{role.name}</Link>
              <small>{role.administrator ? "Every permission, built in" : role.permissions.map(permissionName).join(". ")}</small>
            </ItemContent>
          </Item>
        ))}
      </ItemList>
      <Section title="Add a role">
        <ApiForm method="POST" path="/roles" submit="Add role" done="Role added.">
          <RoleFields available={available_permissions} />
        </ApiForm>
      </Section>
    </>
  );
}
