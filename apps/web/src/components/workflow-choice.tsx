"use client";

import { useState } from "react";
import styles from "./ui.module.css";

/** Which workflow to start. */
export function WorkflowChoice({ workflows, suggested }: { workflows: { id: string; name: string; description: string; archive: boolean }[]; suggested?: string }) {
  const [id, setId] = useState(suggested ?? (workflows.length === 1 ? workflows[0]!.id : ""));
  const chosen = workflows.find((w) => w.id === id);
  return (
    <label className={styles.field}>
      Workflow
      <select name="workflow_id" required value={id} onChange={(event) => setId(event.target.value)}>
        <option value="" disabled>Choose a workflow</option>
        {workflows.map((w) => <option key={w.id} value={w.id}>{w.name}</option>)}
      </select>
      {chosen?.description && <small className={styles.hint}>{chosen.description}</small>}
      {chosen?.archive && <small className={styles.hint}>When the document is approved or completed, it goes into the archive.</small>}
    </label>
  );
}
