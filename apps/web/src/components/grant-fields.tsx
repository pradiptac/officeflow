"use client";

import { useState } from "react";
import type { Group } from "@/lib/types";
import { PersonField } from "./person-field";
import { FormField, Input, Select } from "./ui/field";

type Props = { groups: Group[]; departments: { id: string; path: string }[] };

/** To whom, where and until when a role is given. */
export function GrantFields({ groups, departments }: Props) {
  const [kind, setKind] = useState("person");
  return (
    <>
      <FormField>
        Give it to
        <Select value={kind} onChange={(event) => setKind(event.target.value)}>
          <option value="person">a person</option>
          <option value="group">a group</option>
        </Select>
      </FormField>
      {kind === "person" ? (
        <PersonField />
      ) : (
        <FormField>
          Group
          <Select name="group_id" required defaultValue="">
            <option value="" disabled>Choose a group</option>
            {groups.map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}
          </Select>
        </FormField>
      )}
      <FormField>
        Where
        <Select name="department_id">
          <option value="">Everywhere</option>
          {departments.map((d) => <option key={d.id} value={d.id}>{d.path} and below</option>)}
        </Select>
      </FormField>
      <FormField>
        Effect
        <Select name="effect">
          <option value="allow">Allow what the role contains</option>
          <option value="deny">Forbid it, even if another role allows it</option>
        </Select>
      </FormField>
      <FormField>
        Last day (optional)
        <Input type="date" name="expires_at" />
      </FormField>
    </>
  );
}
