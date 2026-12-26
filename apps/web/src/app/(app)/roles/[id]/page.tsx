import { notFound, redirect } from "next/navigation";
import { ApiButton, ApiForm } from "@/components/api-form";
import { GrantFields } from "@/components/grant-fields";
import { LocalDate } from "@/components/local-date";
import { RoleFields } from "@/components/role-fields";
import { Actions, Back, Empty, Intro } from "@/components/ui/text";
import { Section } from "@/components/ui/section";
import { Item, ItemContent, ItemList } from "@/components/ui/item";
import { Badge } from "@/components/ui/badge";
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
      <Back href="/roles">All roles</Back>
      <h1>{role.name}</h1>
      {role.administrator && <Intro>Built in. It has every permission and cannot be changed.</Intro>}

      <Section title="Who has it">
        {grants.length === 0 ? (
          <Empty>Nobody has this role yet.</Empty>
        ) : (
          <ItemList>
            {grants.map((g) => {
              const name = g.user_name ?? `Group ${g.group_name}`;
              return (
                <Item key={g.id}>
                  <ItemContent>
                    {name}
                    <small>
                      {g.department_name ? `${g.department_name} and below` : "Everywhere"}
                      {g.expires_at && <>, until <LocalDate value={g.expires_at} /></>}
                    </small>
                  </ItemContent>
                  {g.effect === "deny" && <Badge tone="bad">Forbidden</Badge>}
                  <ApiButton
                    method="DELETE"
                    path={`/role-grants/${g.id}`}
                    label={g.effect === "deny" ? "Stop forbidding" : "Take back"}
                    about={name}
                    question={g.effect === "deny" ? `Stop forbidding ${role.name} for ${name}?` : `Take ${role.name} back from ${name}?`}
                  />
                </Item>
              );
            })}
          </ItemList>
        )}
      </Section>

      <Section title="Give this role">
        <ApiForm method="POST" path="/role-grants" fixed={{ role_id: id }} submit="Give role" done="Role given.">
          <GrantFields groups={groups} departments={inTreeOrder(departments).map(({ id, path }) => ({ id, path }))} />
        </ApiForm>
      </Section>

      {!role.administrator && (
        <>
          <Section title="Change this role">
            <ApiForm method="PUT" path={path} submit="Save role" done="Role saved." keep>
              <RoleFields role={role} available={available_permissions} />
            </ApiForm>
          </Section>
          <Section title="Delete">
            <Intro>Only possible when nobody has it any more.</Intro>
            <Actions>
              <ApiButton method="DELETE" path={path} label="Delete role" about={role.name} question={`Delete ${role.name}?`} goTo="/roles" />
            </Actions>
          </Section>
        </>
      )}
    </>
  );
}
