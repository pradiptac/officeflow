"use client";

import { useState } from "react";
import type { Group } from "@/lib/types";
import { PersonField } from "./person-field";
import { Check, Checkbox, FormField, Hint, Input, Select } from "./ui/field";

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
      <FormField>
        Share with
        <Select value={kind} onChange={(event) => setKind(event.target.value)}>
          <option value="person">a person</option>
          {groups.length > 0 && <option value="group">a group</option>}
          {departments.length > 0 && <option value="department">a department</option>}
        </Select>
      </FormField>
      {kind === "person" && <PersonField />}
      {kind === "group" && (
        <FormField>
          Group
          <Select name="group_id" required defaultValue="">
            <option value="" disabled>Choose a group</option>
            {groups.map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}
          </Select>
        </FormField>
      )}
      {kind === "department" && (
        <FormField>
          Members of
          <Select name="department_id" required defaultValue="">
            <option value="" disabled>Choose a department</option>
            {departments.map((d) => <option key={d.id} value={d.id}>{d.path}</option>)}
          </Select>
        </FormField>
      )}
      <FormField>
        What they can do
        <Select value={level} onChange={(event) => setLevel(event.target.value as keyof typeof levels)}>
          <option value="read">Only read it here</option>
          <option value="download">Read and download it</option>
          <option value="edit">Download it, change title and description, and add versions</option>
        </Select>
      </FormField>
      <Checkbox name="can_download" checked={canDownload} readOnly hidden />
      <Checkbox name="can_edit" checked={canEdit} readOnly hidden />
      {!canEdit && (
        <Check>
          <Checkbox name="can_comment" checked={canComment} onChange={(event) => setCanComment(event.target.checked)} /> They can also write comments
        </Check>
      )}
      {level === "read" && (
        <Hint>
          {pages
            ? "They see the pages as pictures, with their email address across each page. People who can reach the document in another way can still download it."
            : "Only PDF files and pictures can be shown like this. For the file in this document they see just the details."}
        </Hint>
      )}
      <FormField>
        Last day (optional)
        <Input type="date" name="expires_at" />
      </FormField>
      <Hint>They get a message, unless somebody has already shared this document with them.</Hint>
    </>
  );
}
