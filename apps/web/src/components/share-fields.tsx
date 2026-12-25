"use client";

import { useState } from "react";
import type { Group } from "@/lib/types";
import { PersonField } from "./person-field";
import styles from "./ui.module.css";

type Props = { groups: Group[]; departments: { id: string; path: string }[]; pages: boolean };

/** Turns the chosen level into two of the fields that the API knows. */
const levels = { read: [false, false], download: [true, false], edit: [true, true] } as const;

/** With whom a document is shared, what they may do and until when. */
export function ShareFields({ groups, departments, pages }: Props) {
  const [kind, setKind] = useState("person");
  const [level, setLevel] = useState<keyof typeof levels>("download");
  const [canComment, setCanComment] = useState(true);
  const [canDownload, canEdit] = levels[level];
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
      <label className={styles.field}>
        What they can do
        <select value={level} onChange={(event) => setLevel(event.target.value as keyof typeof levels)}>
          <option value="read">Only read it here</option>
          <option value="download">Read and download it</option>
          <option value="edit">Download it, change title and description, and add versions</option>
        </select>
      </label>
      <input type="checkbox" name="can_download" checked={canDownload} readOnly hidden />
      <input type="checkbox" name="can_edit" checked={canEdit} readOnly hidden />
      {!canEdit && (
        <label className={styles.check}>
          <input type="checkbox" name="can_comment" checked={canComment} onChange={(event) => setCanComment(event.target.checked)} /> They can also write comments
        </label>
      )}
      {level === "read" && (
        <p className={styles.hint}>
          {pages
            ? "They see the pages as pictures, with their email address across each page. People who can reach the document in another way can still download it."
            : "Only PDF files and pictures can be shown like this. For the file in this document they see just the details."}
        </p>
      )}
      <label className={styles.field}>
        Last day (optional)
        <input type="date" name="expires_at" />
      </label>
    </>
  );
}
