"use client";

import { useRouter } from "next/navigation";
import { useRef, useState } from "react";
import { send } from "@/lib/form";
import type { MyTask } from "@/lib/types";
import styles from "./ui.module.css";

/** Answers a task. Whoever could see the document only because of it goes back to the list. */
export function TaskAnswer({ task }: { task: MyTask }) {
  const router = useRouter();
  const comment = useRef<HTMLTextAreaElement>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function onSubmit(event: React.SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const answer = (event.nativeEvent.submitter as HTMLButtonElement | null)?.value;
    const field = comment.current;
    if (busy || !answer || !field) {
      return;
    }
    if ((answer === "reject" || answer === "return") && !field.value.trim()) {
      field.setCustomValidity("Say why, so that the others can act on it.");
      field.reportValidity();
      return;
    }
    setBusy(true);
    const result = await send("POST", `/workflow-tasks/${task.id}/${answer}`, { comment: field.value });
    setProblem(result);
    if (result === null) {
      if (task.kind !== "correct") {
        router.replace(`/tasks?answer=${task.kind === "review" ? "review" : answer}`);
      }
      router.refresh();
    } else {
      setBusy(false);
    }
  }

  const reasons = [task.can_return && "send it back", task.can_reject && "reject it"].filter(Boolean).join(" or ");
  return (
    <form onSubmit={onSubmit} className={styles.form}>
      <label className={styles.field}>
        {task.kind === "correct" ? "What you have changed (optional)" : reasons ? "Comment" : "Comment (optional)"}
        <textarea ref={comment} rows={3} maxLength={2000} onChange={(event) => event.target.setCustomValidity("")} />
        {reasons && <small className={styles.hint}>Only needed if you {reasons}.</small>}
      </label>
      <div className={`${styles.actions} ${styles.first}`}>
        {task.kind === "approve" && <button className={styles.primary} value="approve" aria-disabled={busy}>Approve</button>}
        {task.kind === "review" && <button className={styles.primary} value="complete" aria-disabled={busy}>I have reviewed it</button>}
        {task.kind === "correct" && <button className={styles.primary} value="complete" aria-disabled={busy}>Corrections are finished</button>}
        {task.can_return && <button className={styles.quiet} value="return" aria-disabled={busy}>Send back</button>}
        {task.can_reject && <button className={styles.danger} value="reject" aria-disabled={busy}>Reject</button>}
      </div>
      {problem && <p role="alert" className={styles.problem}>{problem}</p>}
    </form>
  );
}
