import type { Metadata } from "next";
import Link from "next/link";
import { ApiForm } from "@/components/api-form";
import styles from "@/components/ui.module.css";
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
      <p className={styles.intro}>A department manager looks after the department and everything below it.</p>

      <section className={styles.section} aria-label="All departments">
        {departments.length === 0 ? (
          <p className={styles.empty}>There are no departments yet.{everywhere && " Add the first one below."}</p>
        ) : (
          <Branch departments={departments} parent={null} />
        )}
      </section>

      {(everywhere || places.length > 0) && (
        <section className={styles.section}>
          <h2>Add a department</h2>
          <ApiForm method="POST" path="/departments" submit="Add department" done="Department added.">
            <label className={styles.field}>
              Name
              <input name="name" required maxLength={200} autoComplete="off" />
            </label>
            <label className={styles.field}>
              Code in document numbers (optional)
              <input name="code" maxLength={10} pattern="[A-Z0-9]+" title="Capital letters and digits" autoComplete="off" />
            </label>
            <label className={styles.field}>
              Below
              <select name="parent_id">
                {everywhere && <option value="">Nothing, it is at the top</option>}
                {places.map((d) => <option key={d.id} value={d.id}>{d.path}</option>)}
              </select>
            </label>
          </ApiForm>
        </section>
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
