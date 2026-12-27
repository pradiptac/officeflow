import { listPath } from "./documents";
import type { Message, WorkflowState } from "./types";
import { request, states } from "./workflow";

/** What a message is about, if that is not a single document. */
const subjects: Partial<Record<Message["kind"], string>> = {
  ending: "Retention periods that end soon",
  ending_own: "Your documents whose retention period ends soon",
  destruction: "Request to destroy documents",
  destruction_answer: "Request to destroy documents",
  destruction_own: "Your documents that will be destroyed",
};
export const subject = ({ kind, document }: Pick<Message, "kind" | "document">): string => subjects[kind] ?? document?.title ?? "A document that you can no longer see";

const answers: Partial<Record<Message["state"], string>> = { approved: "Approved", rejected: "Rejected", cancelled: "Stopped" };

/** What a message says, without the name of the document. */
export function news({ kind, task, step, state, from, current, comments }: Pick<Message, "kind" | "task" | "step" | "state" | "from" | "current" | "comments">): string {
  switch (kind) {
    case "finished":
      return `The workflow has ended${state && `: ${states[state as WorkflowState].toLowerCase()}`}`;
    case "ending":
    case "ending_own":
      return "Nothing is deleted by itself. Look at them in time";
    case "destruction":
      return current ? `${from?.name ?? "Somebody"} asks for approval` : "Somebody asked for approval (settled)";
    case "destruction_answer":
      return `${answers[state] ?? "Answered"}${from ? ` by ${from.name}` : ""}`;
    case "destruction_own":
      return current ? "Somebody has approved it. Say in time if one of them is still needed" : "Settled";
  }
  if (kind === "shared") {
    return `Shared with you${from ? ` by ${from.name}` : ""}${current ? "" : " (not any more)"}`;
  }
  if (kind === "comment") {
    if (!from) {
      return current ? "Comments" : "Comments (removed)";
    }
    return comments > 1 ? `${comments} comments, the first by ${from.name}` : `Comment by ${from.name}`;
  }
  const settled = current ? "" : " (settled)";
  if (kind === "stuck") {
    return `Nobody was found for “${step}”${current ? ". Please add somebody" : settled}`;
  }
  if (!task) {
    return `An answer is overdue in “${step}”${settled}`;
  }
  const what = request({ kind: task.kind, step });
  return [
    kind === "overdue" ? `Overdue: ${what}` : what,
    from ? `, given to you by ${from.name}` : task.for ? `, instead of ${task.for.name}` : task.escalated ? ", because others have not answered in time" : "",
    settled,
  ].join("");
}

/** Where to act: usually on the page of the document. */
export const place = ({ kind, instance_id, request_id, document }: Pick<Message, "kind" | "instance_id" | "request_id" | "document">): string | null =>
  kind === "ending" ? listPath({ place: "ending" })
  : kind === "ending_own" ? listPath({ place: "my-ending" })
  : kind === "destruction_own" ? listPath({ place: "my-destruction" })
  : request_id ? `/retention/destruction/${request_id}`
  : document && (kind === "stuck" ? `/workflows/${instance_id}` : `/documents/${document.id}${kind === "comment" ? "#comments" : ""}`);
