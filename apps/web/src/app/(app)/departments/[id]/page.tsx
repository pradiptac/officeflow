import Link from "next/link";
import { notFound } from "next/navigation";
import { ApiButton, ApiForm } from "@/components/api-form";
import { PersonField } from "@/components/person-field";
import { RuleSelect } from "@/components/rule-select";
import styles from "@/components/ui.module.css";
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
      <Link href="/departments" className={styles.back}>All departments</Link>
      <h1>{department.name}</h1>
      {parent && <p className={styles.intro}>Part of <Link href={`/departments/${parent.id}`}>{parent.path}</Link></p>}
      <p className={styles.after}><Link href={listPath({ place: id })}>Documents of this department</Link></p>

      <section className={styles.section}>
        <h2>Members</h2>
        {members.length === 0 ? (
          <p className={styles.empty}>Nobody belongs to this department yet.</p>
        ) : (
          <ul className={styles.list}>
            {members.map((user) => {
              const name = user.name || user.email;
              const manager = department.managers.includes(user.id);
              return (
                <li key={user.id} className={styles.row}>
                  <span className={styles.what}>{name}{user.name && <small>{user.email}</small>}</span>
                  {manager && <span className={styles.mark}>Manager</span>}
                  {user.status === "disabled" && <span className={styles.mark} data-tone="bad">Disabled</span>}
                  {manage && (
                    <>
                      <ApiButton method="POST" path={`${path}/members`} body={{ user_id: user.id, manager: !manager }} label={manager ? "Make member" : "Make manager"} about={name} />
                      <ApiButton method="DELETE" path={`${path}/members/${user.id}`} label="Remove" about={name} question={`Remove ${name} from ${department.name}?`} />
                    </>
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </section>

      {department.can_set_retention && policies.length > 0 && (
        <section className={styles.section}>
          <h2>Retention</h2>
          <ApiForm method="PUT" path={`${path}/retention-policy`} submit="Save rule" done="Saved. It counts for new documents." keep inline>
            <label className={styles.field}>
              How long new documents are kept
              <RuleSelect rules={rulesFor(policies)} current={policies.find((r) => r.id === department.retention_policy_id) ?? null} none={parent ? "As in the department above" : "No rule"} />
            </label>
          </ApiForm>
          <p className={styles.hint}>A rule in the template of a document goes first. Documents that are here already keep theirs.</p>
        </section>
      )}

      {manage && (
        <>
          <section className={styles.section}>
            <h2>Add a member</h2>
            <ApiForm method="POST" path={`${path}/members`} submit="Add member" done="Member added.">
              <PersonField />
              <label className={styles.check}>
                <input type="checkbox" name="manager" /> Manages this department and those below it
              </label>
            </ApiForm>
          </section>

          <section className={styles.section}>
            <h2>Name and code</h2>
            <ApiForm method="PATCH" path={path} submit="Save name" done="Saved. A new code counts for new documents." keep inline>
              <label className={styles.field}>
                Name
                <input name="name" defaultValue={department.name} required maxLength={200} autoComplete="off" />
              </label>
              <label className={styles.field}>
                Code in document numbers (optional)
                <input name="code" data-as="text" defaultValue={department.code ?? ""} maxLength={10} pattern="[A-Z0-9]+" title="Capital letters and digits" autoComplete="off" />
              </label>
            </ApiForm>
          </section>

          {mayMove && (
            <section className={styles.section}>
              <h2>Move</h2>
              <ApiForm method="PATCH" path={path} submit="Move department" done="Department moved." keep inline>
                <label className={styles.field}>
                  Below
                  <select name="parent_id" defaultValue={department.parent_id ?? ""}>
                    {everywhere && <option value="">Nothing, it is at the top</option>}
                    {places.map((d) => <option key={d.id} value={d.id}>{d.path}</option>)}
                  </select>
                </label>
              </ApiForm>
            </section>
          )}

          <section className={styles.section}>
            <h2>Delete</h2>
            <p className={styles.intro}>Only possible when it has no documents (also in the trash), departments, members or roles any more.</p>
            <div className={styles.actions}>
              <ApiButton method="DELETE" path={path} label="Delete department" about={department.name} question={`Delete ${department.name}?`} goTo="/departments" />
            </div>
          </section>
        </>
      )}
    </>
  );
}
