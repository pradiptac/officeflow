import { ApiButton, ApiForm } from "@/components/api-form";
import { PersonField } from "@/components/person-field";
import { Actions, Back, Empty, Intro } from "@/components/ui/text";
import { Section } from "@/components/ui/section";
import { Item, ItemContent, ItemList } from "@/components/ui/item";
import { Badge } from "@/components/ui/badge";
import { FormField, Input } from "@/components/ui/field";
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
      <Back href="/groups">All groups</Back>
      <h1>{group.name}</h1>

      <Section title="Members">
        {members.length === 0 ? (
          <Empty>Nobody belongs to this group yet.</Empty>
        ) : (
          <ItemList>
            {members.map((user) => {
              const name = user.name || user.email;
              return (
                <Item key={user.id}>
                  <ItemContent>{name}{user.name && <small>{user.email}</small>}</ItemContent>
                  {user.status === "disabled" && <Badge tone="bad">Disabled</Badge>}
                  {manage && <ApiButton method="DELETE" path={`${path}/members/${user.id}`} label="Remove" about={name} question={`Remove ${name} from ${group.name}?`} />}
                </Item>
              );
            })}
          </ItemList>
        )}
      </Section>

      {manage && (
        <>
          <Section title="Add a member">
            <ApiForm method="POST" path={`${path}/members`} submit="Add member" done="Member added.">
              <PersonField />
            </ApiForm>
          </Section>
          <Section title="Rename">
            <ApiForm method="PATCH" path={path} submit="Save name" done="Name saved." keep inline>
              <FormField>
                Name
                <Input name="name" defaultValue={group.name} required maxLength={200} autoComplete="off" />
              </FormField>
            </ApiForm>
          </Section>
          <Section title="Delete">
            <Intro>The people stay. A group that has a role must lose it first.</Intro>
            <Actions>
              <ApiButton method="DELETE" path={path} label="Delete group" about={group.name} question={`Delete ${group.name}?`} goTo="/groups" />
            </Actions>
          </Section>
        </>
      )}
    </>
  );
}
