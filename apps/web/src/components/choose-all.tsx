"use client";

import styles from "./ui.module.css";

/** Checks or clears all checkboxes with a name in the same form. */
export function ChooseAll({ name, label }: { name: string; label: string }) {
  return (
    <label className={styles.check}>
      <input
        type="checkbox"
        onChange={({ target }) => {
          for (const box of target.form?.querySelectorAll<HTMLInputElement>(`input[name="${CSS.escape(name)}"]`) ?? []) {
            box.checked = target.checked;
          }
        }}
      /> {label}
    </label>
  );
}
