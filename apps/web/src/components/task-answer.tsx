"use client";

import { useRouter } from "next/navigation";
import { useRef, useState } from "react";
import { send } from "@/lib/form";
import type { MyTask } from "@/lib/types";
import { FormField, Hint, Textarea, stacked } from "./ui/field";
import { Actions, Outcome } from "./ui/text";
import { Button } from "./ui/button";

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
    <form onSubmit={onSubmit} className={stacked}>
      <FormField>
        {task.kind === "correct" ? "What you have changed (optional)" : reasons ? "Comment" : "Comment (optional)"}
        <Textarea ref={comment} rows={3} maxLength={2000} onChange={(event) => event.target.setCustomValidity("")} />
        {reasons && <Hint as="small">Only needed if you {reasons}.</Hint>}
      </FormField>
      <Actions className="mt-0">
        {task.kind === "approve" && <Button value="approve" aria-disabled={busy}>Approve</Button>}
        {task.kind === "review" && <Button value="complete" aria-disabled={busy}>I have reviewed it</Button>}
        {task.kind === "correct" && <Button value="complete" aria-disabled={busy}>Corrections are finished</Button>}
        {task.can_return && <Button variant="outline" value="return" aria-disabled={busy}>Send back</Button>}
        {task.can_reject && <Button variant="destructive" value="reject" aria-disabled={busy}>Reject</Button>}
      </Actions>
      {problem && <Outcome role="alert">{problem}</Outcome>}
    </form>
  );
}
