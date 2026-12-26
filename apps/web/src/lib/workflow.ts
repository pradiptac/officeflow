import type { Tone } from "@/components/ui/badge";
import type { Instance, InstanceDetails, MyTask, Named, Step, StepRecord, Task, Workflow, WorkflowEvent, WorkflowState } from "./types";

export const states: Record<WorkflowState, string> = {
  running: "Running",
  returned: "Waiting for corrections",
  approved: "Approved",
  completed: "Completed",
  rejected: "Rejected",
  cancelled: "Cancelled",
};

export const hasEnded = (state: WorkflowState) => state !== "running" && state !== "returned";

/** The workflows that can be started for documents with this template, or without one. */
export const usableFor = (workflows: Workflow[], template: string | undefined): (Named & { description: string; archive: boolean })[] =>
  workflows.flatMap(({ id, name, definition }) => (definition && (definition.template_id === null || definition.template_id === template) ? [{ id, name, description: definition.description, archive: definition.archive }] : []));

/** What a list of documents says about a workflow. An approval only counts for the version it was given for. */
export function mark(workflow: { state: WorkflowState; document_version: number } | null, version: number): string | null {
  if (!workflow || (hasEnded(workflow.state) && (workflow.state !== "approved" || workflow.document_version !== version))) {
    return null;
  }
  return workflow.state === "running" ? "In a workflow" : states[workflow.state];
}

/** What somebody is asked to do. */
export const request = (task: Pick<MyTask, "kind" | "step">) => (task.kind === "correct" ? "Correct the document" : `${task.kind === "approve" ? "Approve" : "Review"}: ${task.step}`);

/** A step of the definition together with what has happened to it. */
export type Progress = {
  key: string;
  name: string;
  what: string;
  state: "ahead" | "active" | "done" | "refused" | "stopped" | "skipped";
  record?: StepRecord;
  ways: { name: string; steps: Progress[] }[];
};

/**
 * All steps in the order of the definition. A step can begin several times, if something
 * was sent back; the last time counts.
 */
export function progress({ workflow, steps, state }: Pick<InstanceDetails, "workflow" | "steps" | "state">): Progress[] {
  const last = new Map(steps.map((s) => [s.key, s]));
  const ended = hasEnded(state);
  const walk = (list: Step[]): Progress[] =>
    list.map((step) => {
      const found = last.get(step.key);
      const record = found?.state === "stopped" && !ended ? undefined : found; // it was undone and begins again later
      const chosen = record?.way ?? null;
      return {
        key: step.key,
        name: step.name,
        what: what(step),
        state: record?.state ?? (ended ? "skipped" : "ahead"),
        record,
        ways: (step.branches ?? []).filter((_, i) => chosen === null || i === chosen).map((b) => ({ name: b.name, steps: walk(b.steps) })),
      };
    });
  return walk(workflow.steps);
}

export function what({ type, mode, quorum }: Step): string {
  const who = { any: "one person decides", all: "everybody has to agree", in_order: "everybody has to agree, one after the other", quorum: quorum === 1 ? "one person has to agree" : `${quorum} have to agree` }[mode ?? "any"];
  const review = { any: "one person looks at it", all: "everybody looks at it", in_order: "everybody looks at it, one after the other", quorum: quorum === 1 ? "one person looks at it" : `${quorum} look at it` }[mode ?? "any"];
  return { approval: `Approval, ${who}`, review: `Review, ${review}`, choice: "Depends on the document", parallel: "At the same time", wait: "Waiting time" }[type];
}

/** What became of a task. */
export const answers: Record<Exclude<Task["state"], "closed">, string> = {
  waiting: "comes later",
  open: "has not answered yet",
  approved: "has approved",
  reviewed: "has reviewed it",
  returned: "has sent it back",
  rejected: "has rejected it",
  corrected: "has corrected it",
};

export const list = (names: string[]) => (names.length < 2 ? names.join() : `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`);

/** An entry of the history in words. A date belongs to the end of the text. */
export function sentence({ actor, kind, step: key, details }: WorkflowEvent, { workflow, names }: Pick<InstanceDetails, "workflow" | "names">): { text: string; date?: string; comment?: string } {
  const find = (steps: Step[], wanted: unknown): Step | undefined => {
    for (const s of steps) {
      const found = s.key === wanted ? s : find((s.branches ?? []).flatMap((b) => b.steps), wanted);
      if (found) {
        return found;
      }
    }
  };
  const quoted = (wanted: unknown) => `“${find(workflow.steps, wanted)?.name ?? String(wanted)}”`;
  const name = (id: unknown) => names[String(id)] ?? "somebody";
  const instead = (user: unknown, meant: unknown) => (meant === undefined || meant === user ? name(user) : `${name(user)} instead of ${name(meant)}`);
  const who = actor?.name ?? "The system";
  const step = quoted(key);
  const people = list(((details.people ?? []) as { user: string; for: string }[]).map((p) => instead(p.user, p.for)));
  const comment = typeof details.comment === "string" && details.comment ? details.comment : undefined;
  const meant = details.for === undefined ? "" : ` instead of ${name(details.for)}`;
  switch (kind) {
    case "started":
      return { text: `${who} started the workflow for version ${details.version} of the document.` };
    case "step_started": {
      const missing = details.missing ? ` ${people ? "More people are" : "Nobody was found, so somebody is"} needed.` : "";
      const text = `${step} began.${people && ` Asked: ${people}.`}${missing}`;
      return typeof details.due === "string" ? { text: `${text} Due on`, date: details.due } : { text };
    }
    case "way_chosen":
      return { text: `${step} was decided by the document: “${details.way}”.` };
    case "waiting":
      return { text: `${step} began. The workflow waits until`, date: String(details.until) };
    case "wait_over":
      return { text: `${step} is over.` };
    case "task_approved":
      return { text: `${who} approved ${step}${meant}.`, comment };
    case "task_reviewed":
      return { text: `${who} reviewed the document for ${step}${meant}.`, comment };
    case "task_returned":
      return { text: `${who} sent the document back in ${step}${meant}.`, comment };
    case "task_rejected":
      return { text: `${who} rejected the document in ${step}${meant}.`, comment };
    case "task_corrected":
      return { text: `${who} finished the corrections.`, comment };
    case "step_done":
      return { text: `${step} is done.` };
    case "sent_back":
      return { text: details.to === "author" ? `The document went back to ${name(details.user)} for corrections.` : `The workflow went back to ${quoted(details.to)}.` };
    case "overdue":
      return { text: `${step} is overdue.` };
    case "escalated":
      return { text: `${step} is overdue. Now one of these people decides: ${people}.` };
    case "reassigned":
      return { text: `${who} gave ${details.from === actor?.id ? "their task" : `the task of ${name(details.from)}`}${key && ` in ${step}`} to ${name(details.user)}.`, comment };
    case "person_added":
      return { text: `${who} added ${name(details.user)} to ${step}.` };
    case "cancelled":
      return { text: `${who} cancelled the workflow.`, comment };
    case "finished":
      return { text: `The workflow ended: ${(states[details.state as WorkflowState] ?? String(details.state)).toLowerCase()}, version ${details.version} of the document.` };
  }
  return { text: `${who}: ${kind}` };
}

export const isLate = (due: string | null, now = Date.now()) => due !== null && Date.parse(due) <= now;

export const instanceMarks = (i: Pick<Instance, "state" | "overdue" | "needs_help">): { text: string; tone: Tone }[] => [
  { text: states[i.state], tone: i.state === "rejected" ? "bad" : i.state === "running" ? "info" : i.state === "approved" || i.state === "completed" ? "good" : "neutral" },
  ...(i.overdue ? [{ text: "Overdue", tone: "bad" as const }] : []),
  ...(i.needs_help ? [{ text: "Needs help", tone: "bad" as const }] : []),
];
