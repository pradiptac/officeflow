import type { Message } from "./types";
import { request, states } from "./workflow";

/** What a message says, without the name of the document. */
export function news({ kind, task, step, state, from, current, comments }: Pick<Message, "kind" | "task" | "step" | "state" | "from" | "current" | "comments">): string {
  if (kind === "finished") {
    return `The workflow has ended${state && `: ${states[state].toLowerCase()}`}`;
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
export const place = ({ kind, instance_id, document }: Pick<Message, "kind" | "instance_id" | "document">): string | null =>
  document && (kind === "stuck" ? `/workflows/${instance_id}` : `/documents/${document.id}${kind === "comment" ? "#comments" : ""}`);
