import type { Metadata } from "next";
import Link from "next/link";
import { ApiForm } from "@/components/api-form";
import styles from "@/components/ui.module.css";
import { Empty, Intro } from "@/components/ui/text";
import { Section } from "@/components/ui/section";
import { FormField, Input, Select } from "@/components/ui/field";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import { inTreeOrder } from "@/lib/tree";
import type { Department } from "@/lib/types";

export const metadata: Metadata = { title: "Departments" };

export default async function Departments() {
  const [{ may }, { departments }] = await Promise.all([signedIn(), load<{ departments: Department[] }>("/departments")]);
  const places = inTreeOrder(departments).filter((d) => d.can_manage);
  const everywhere = may("departments.manage");
  return (
    <>
      <h1>Departments</h1>
      <Intro>A department manager looks after the department and everything below it.</Intro>

      <Section aria-label="All departments">
        {departments.length === 0 ? (
          <Empty>There are no departments yet.{everywhere && " Add the first one below."}</Empty>
        ) : (
          <Branch departments={departments} parent={null} />
        )}
      </Section>

      {(everywhere || places.length > 0) && (
        <Section title="Add a department">
          <ApiForm method="POST" path="/departments" submit="Add department" done="Department added.">
            <FormField>
              Name
              <Input name="name" required maxLength={200} autoComplete="off" />
            </FormField>
            <FormField>
              Code in document numbers (optional)
              <Input name="code" maxLength={10} pattern="[A-Z0-9]+" title="Capital letters and digits" autoComplete="off" />
            </FormField>
            <FormField>
              Below
              <Select name="parent_id">
                {everywhere && <option value="">Nothing, it is at the top</option>}
                {places.map((d) => <option key={d.id} value={d.id}>{d.path}</option>)}
              </Select>
            </FormField>
          </ApiForm>
        </Section>
      )}
    </>
  );
}

function Branch({ departments, parent }: { departments: Department[]; parent: string | null }) {
  const here = departments.filter((d) => d.parent_id === parent);
  if (here.length === 0) {
    return null;
  }
  return (
    <ul className={parent === null ? styles.tree : undefined}>
      {here.map((d) => (
        <li key={d.id}>
          <Link href={`/departments/${d.id}`}>{d.name}</Link>{" "}
          <small>{d.members === 1 ? "1 member" : `${d.members} members`}</small>
          <Branch departments={departments} parent={d.id} />
        </li>
      ))}
    </ul>
  );
}
