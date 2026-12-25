import type { Absence } from "@/lib/types";
import { ApiButton, ApiForm } from "./api-form";
import { LocalDate } from "./local-date";
import { PersonField } from "./person-field";
import styles from "./ui.module.css";

/** Who gets the tasks of a person while they are away. */
export function AbsenceForm({ user, name, absence }: { user: string; name?: string; absence: Absence | null }) {
  const path = `/users/${user}/absence`;
  const day = (value: string) => <LocalDate value={`${value}T00:00:00`} />; // this day everywhere
  return (
    <>
      {absence && (
        <ul className={`${styles.list} ${styles.after}`}>
          <li className={styles.row}>
            <span className={styles.what}>
              {absence.deputy.name}
              <small>gets new tasks from {day(absence.first_day)} to {day(absence.last_day)}</small>
            </span>
            <ApiButton method="DELETE" path={path} label="Remove" about={`absence with ${absence.deputy.name} as deputy`} />
          </li>
        </ul>
      )}
      <div className={styles.after}>
        <ApiForm method="PUT" path={path} submit="Save absence" done="Saved.">
          <PersonField label="Deputy" name="deputy_id" />
          <label className={styles.field}>
            First day away
            <input type="date" name="first_day" data-as="day" required />
          </label>
          <label className={styles.field}>
            Last day away
            <input type="date" name="last_day" data-as="day" required />
          </label>
          <p>
            New tasks go to the deputy, who can then see these documents. Tasks that are already there stay with {name ?? "you"}.
            {absence && " Saving replaces what is written above."}
          </p>
        </ApiForm>
      </div>
    </>
  );
}
