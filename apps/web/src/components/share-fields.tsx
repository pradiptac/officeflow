"use client";

import { useState } from "react";
import type { Group } from "@/lib/types";
import { PersonField } from "./person-field";
import styles from "./ui.module.css";

type Props = { groups: Group[]; departments: { id: string; path: string }[] };

/** With whom a document is shared, what they may do and until when. */
export function ShareFields({ groups, departments }: Props) {
  const [kind, setKind] = useState("person");
  return (
    <>
      <label className={styles.field}>
        Share with
        <select value={kind} onChange={(event) => setKind(event.target.value)}>
          <option value="person">a person</option>
          {groups.length > 0 && <option value="group">a group</option>}
          {departments.length > 0 && <option value="department">a department</option>}
        </select>
      </label>
      {kind === "person" && <PersonField />}
      {kind === "group" && (
        <label className={styles.field}>
          Group
          <select name="group_id" required defaultValue="">
            <option value="" disabled>Choose a group</option>
            {groups.map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}
          </select>
        </label>
      )}
      {kind === "department" && (
        <label className={styles.field}>
          Members of
          <select name="department_id" required defaultValue="">
            <option value="" disabled>Choose a department</option>
            {departments.map((d) => <option key={d.id} value={d.id}>{d.path}</option>)}
          </select>
        </label>
      )}
      <label className={styles.check}>
        <input type="checkbox" name="can_edit" /> Can also change the title and description, and add versions
      </label>
      <label className={styles.field}>
        Last day (optional)
        <input type="date" name="expires_at" />
      </label>
    </>
  );
}
