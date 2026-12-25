"use client";

import { useState } from "react";
import type { Group } from "@/lib/types";
import { PersonField } from "./person-field";
import styles from "./ui.module.css";

type Props = { groups: Group[]; departments: { id: string; path: string }[] };

/** To whom, where and until when a role is given. */
export function GrantFields({ groups, departments }: Props) {
  const [kind, setKind] = useState("person");
  return (
    <>
      <label className={styles.field}>
        Give it to
        <select value={kind} onChange={(event) => setKind(event.target.value)}>
          <option value="person">a person</option>
          <option value="group">a group</option>
        </select>
      </label>
      {kind === "person" ? (
        <PersonField />
      ) : (
        <label className={styles.field}>
          Group
          <select name="group_id" required defaultValue="">
            <option value="" disabled>Choose a group</option>
            {groups.map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}
          </select>
        </label>
      )}
      <label className={styles.field}>
        Where
        <select name="department_id">
          <option value="">Everywhere</option>
          {departments.map((d) => <option key={d.id} value={d.id}>{d.path} and below</option>)}
        </select>
      </label>
      <label className={styles.field}>
        Effect
        <select name="effect">
          <option value="allow">Allow what the role contains</option>
          <option value="deny">Forbid it, even if another role allows it</option>
        </select>
      </label>
      <label className={styles.field}>
        Last day (optional)
        <input type="date" name="expires_at" />
      </label>
    </>
  );
}
