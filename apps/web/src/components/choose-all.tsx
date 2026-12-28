"use client";

import { Check, Checkbox } from "./ui/field";

/** Checks or clears all checkboxes with a name in the same form. */
export function ChooseAll({ name, label }: { name: string; label: string }) {
  return (
    <Check>
      <Checkbox
        onChange={({ target }) => {
          for (const box of target.form?.querySelectorAll<HTMLInputElement>(`input[name="${CSS.escape(name)}"]:enabled`) ?? []) {
            box.checked = target.checked;
          }
        }}
      /> {label}
    </Check>
  );
}
