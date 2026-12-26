"use client";

import { useState } from "react";
import { understand, unknownProblem } from "@/lib/form";
import styles from "./ui.module.css";

/** Saves something as a table. It arrives completely or not at all. */
export function Export({ path, done }: { path: string; done: string }) {
  const [state, setState] = useState<{ busy?: boolean; problem?: string; done?: string }>({});

  async function save() {
    if (state.busy) {
      return;
    }
    setState({ busy: true });
    try {
      const response = await fetch(`/api/v1${path}`);
      if (!response.ok) {
        setState({ problem: understand(response.status, await response.text()).problem });
        return;
      }
      const link = document.createElement("a");
      link.href = URL.createObjectURL(await response.blob());
      link.download = /filename="([^"]+)"/.exec(response.headers.get("Content-Disposition") ?? "")?.[1] ?? "table.csv";
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 60_000);
      setState({ done });
    } catch {
      setState({ problem: unknownProblem });
    }
  }

  return (
    <div className={styles.inlineForm}>
      <button type="button" className={styles.quiet} aria-disabled={state.busy} onClick={save}>{state.busy ? "Exporting…" : "Export as a table"}</button>
      <p role="status" className={state.problem ? styles.problem : styles.done}>{state.problem ?? state.done}</p>
    </div>
  );
}
