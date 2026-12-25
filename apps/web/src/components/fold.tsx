import type { ReactNode } from "react";
import styles from "./ui.module.css";

/** Something that is only shown when somebody wants it. */
export function Fold({ title, open, children }: { title: string; open?: boolean; children: ReactNode }) {
  return (
    <details className={styles.fold} open={open}>
      <summary>{title}</summary>
      <div>{children}</div>
    </details>
  );
}
