import Link from "next/link";
import { notFound } from "next/navigation";
import { ApiButton, ApiForm } from "@/components/api-form";
import { PersonField } from "@/components/person-field";
import { RuleSelect } from "@/components/rule-select";
import { Actions, Back, Empty, Intro } from "@/components/ui/text";
import { Section } from "@/components/ui/section";
import { Item, ItemContent, ItemList } from "@/components/ui/item";
import { Badge } from "@/components/ui/badge";
import { Check, Checkbox, FormField, Hint, Input, Select } from "@/components/ui/field";
import { load, loadAll } from "@/lib/api";
import { listPath } from "@/lib/documents";
import { signedIn } from "@/lib/me";
import { rulesFor } from "@/lib/retention";
import { branch, inTreeOrder } from "@/lib/tree";
import type { Department, RetentionRule, User } from "@/lib/types";

export default async function DepartmentPage({ params }: { params: Promise<{ id: string }> }) {
  const id = encodeURIComponent((await params).id);
  const [{ may }, { departments }] = await Promise.all([signedIn(), load<{ departments: Department[] }>("/departments")]);
  const nodes = inTreeOrder(departments);
  const department = nodes.find((d) => d.id === id);
  if (!department) {
    notFound();
  }
  const [members, { policies }] = await Promise.all([
    loadAll<"users", User>(`/users?department=${id}`, "users"),
    department.can_set_retention ? load<{ policies: RetentionRule[] }>("/retention-policies?all=true") : { policies: [] },
  ]);
  const manage = department.can_manage;
  const everywhere = may("departments.manage");
  // Moving also takes it away from where it is now.
  const parent = nodes.find((d) => d.id === department.parent_id);
  const own = branch(nodes, id);
  const places = nodes.filter((d) => d.can_manage && !own.has(d.id));
  const mayMove = manage && (parent ? parent.can_manage : everywhere);
  const path = `/departments/${id}`;
  return (
    <>
      <Back href="/departments">All departments</Back>
      <h1>{department.name}</h1>
      {parent && <Intro>Part of <Link href={`/departments/${parent.id}`}>{parent.path}</Link></Intro>}
      <p className="mt-3"><Link href={listPath({ place: id })}>Documents of this department</Link></p>

      <Section title="Members">
        {members.length === 0 ? (
          <Empty>Nobody belongs to this department yet.</Empty>
        ) : (
          <ItemList>
            {members.map((user) => {
              const name = user.name || user.email;
              const manager = department.managers.includes(user.id);
              return (
                <Item key={user.id}>
                  <ItemContent>{name}{user.name && <small>{user.email}</small>}</ItemContent>
                  {manager && <Badge>Manager</Badge>}
                  {user.status === "disabled" && <Badge tone="bad">Disabled</Badge>}
                  {manage && (
                    <>
                      <ApiButton method="POST" path={`${path}/members`} body={{ user_id: user.id, manager: !manager }} label={manager ? "Make member" : "Make manager"} about={name} />
                      <ApiButton method="DELETE" path={`${path}/members/${user.id}`} label="Remove" about={name} question={`Remove ${name} from ${department.name}?`} />
                    </>
                  )}
                </Item>
              );
            })}
          </ItemList>
        )}
      </Section>

      {department.can_set_retention && policies.length > 0 && (
        <Section title="Retention">
          <ApiForm method="PUT" path={`${path}/retention-policy`} submit="Save rule" done="Saved. It counts for new documents." keep inline>
            <FormField>
              How long new documents are kept
              <RuleSelect rules={rulesFor(policies)} current={policies.find((r) => r.id === department.retention_policy_id) ?? null} none={parent ? "As in the department above" : "No rule"} />
            </FormField>
          </ApiForm>
          <Hint>A rule in the template of a document goes first. Documents that are here already keep theirs.</Hint>
        </Section>
      )}

      {manage && (
        <>
          <Section title="Add a member">
            <ApiForm method="POST" path={`${path}/members`} submit="Add member" done="Member added.">
              <PersonField />
              <Check>
                <Checkbox name="manager" /> Manages this department and those below it
              </Check>
            </ApiForm>
          </Section>

          <Section title="Name and code">
            <ApiForm method="PATCH" path={path} submit="Save name" done="Saved. A new code counts for new documents." keep inline>
              <FormField>
                Name
                <Input name="name" defaultValue={department.name} required maxLength={200} autoComplete="off" />
              </FormField>
              <FormField>
                Code in document numbers (optional)
                <Input name="code" data-as="text" defaultValue={department.code ?? ""} maxLength={10} pattern="[A-Z0-9]+" title="Capital letters and digits" autoComplete="off" />
              </FormField>
            </ApiForm>
          </Section>

          {mayMove && (
            <Section title="Move">
              <ApiForm method="PATCH" path={path} submit="Move department" done="Department moved." keep inline>
                <FormField>
                  Below
                  <Select name="parent_id" defaultValue={department.parent_id ?? ""}>
                    {everywhere && <option value="">Nothing, it is at the top</option>}
                    {places.map((d) => <option key={d.id} value={d.id}>{d.path}</option>)}
                  </Select>
                </FormField>
              </ApiForm>
            </Section>
          )}

          <Section title="Delete">
            <Intro>Only possible when it has no documents (also in the trash), departments, members or roles any more.</Intro>
            <Actions>
              <ApiButton method="DELETE" path={path} label="Delete department" about={department.name} question={`Delete ${department.name}?`} goTo="/departments" />
            </Actions>
          </Section>
        </>
      )}
    </>
  );
}
