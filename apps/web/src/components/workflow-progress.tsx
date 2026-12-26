import type { InstanceDetails, StepRecord, Task } from "@/lib/types";
import { answers, instanceMarks, progress, sentence, type Progress } from "@/lib/workflow";
import { ApiForm } from "./api-form";
import { Fold } from "./ui/fold";
import { LocalDate } from "./local-date";
import { PersonField } from "./person-field";
import styles from "./ui.module.css";
import { Badge } from "./ui/badge";
import { FormField, Hint, Textarea } from "./ui/field";
import { ItemMeta } from "./ui/item";
import { Notice } from "./ui/text";

export function InstanceMarks({ instance }: { instance: Parameters<typeof instanceMarks>[0] }) {
  return instanceMarks(instance).map((m) => <Badge key={m.text} tone={m.tone}>{m.text}</Badge>);
}

/** The steps of a workflow like a routing slip: who has answered what, and where it is now. */
export function WorkflowProgress({ instance }: { instance: InstanceDetails }) {
  const correcting = instance.corrections.find((t) => t.state === "open");
  return (
    <>
      <Steps steps={progress(instance)} rejected={instance.state === "rejected"} />
      {correcting && <Notice tone="info">{correcting.user.name} is asked to correct the document. Then the workflow begins again, because nobody has seen the changes.</Notice>}
    </>
  );
}

function Steps({ steps, rejected }: { steps: Progress[]; rejected: boolean }) {
  const words = { ahead: "Comes later", active: "Now", done: "Done", refused: rejected ? "Rejected" : "Sent back", stopped: "Stopped", skipped: "Not reached" };
  return (
    <ol className={styles.steps}>
      {steps.map((s) => (
        <li key={s.key} data-state={s.state} aria-current={s.state === "active" ? "step" : undefined}>
          <p><strong>{s.name}</strong> <span className={styles.stepState}>{words[s.state]}</span></p>
          <Hint>{s.what}{s.record && <Due step={s.record} />}</Hint>
          {s.record && <Answers tasks={s.record.tasks} />}
          {s.ways.map((w) => (
            <div key={w.name}>
              <p className={styles.way}>{w.name}</p>
              {w.steps.length > 0 ? <Steps steps={w.steps} rejected={rejected} /> : <Hint>Nothing more to do.</Hint>}
            </div>
          ))}
        </li>
      ))}
    </ol>
  );
}

function Due({ step }: { step: StepRecord }) {
  return step.due_at && step.state === "active" ? <>, {step.type === "wait" ? "until" : "due on"} <LocalDate value={step.due_at} /></> : null;
}

function Answers({ tasks }: { tasks: Task[] }) {
  const shown = tasks.flatMap((t) => (t.state === "closed" ? [] : [{ ...t, text: answers[t.state] }])); // the history tells who was asked before
  return shown.length > 0 && (
    <ul className={styles.answers}>
      {shown.map((t) => (
        <li key={t.id}>
          {t.user.name}{t.for && `, instead of ${t.for.name},`} {t.text}{t.ended_at && <>, <LocalDate value={t.ended_at} /></>}
          {t.comment && <q>{t.comment}</q>}
        </li>
      ))}
    </ul>
  );
}

/** Everything that has happened, the newest at the end. */
export function WorkflowHistory({ instance }: { instance: InstanceDetails }) {
  return (
    <ol className={styles.history}>
      {instance.events.map((event, i) => {
        const { text, date, comment } = sentence(event, instance);
        return (
          <li key={i}>
            <ItemMeta><LocalDate value={event.at} time /></ItemMeta>
            <span>
              {text}{date && <> <LocalDate value={date} />.</>}
              {comment && <q>{comment}</q>}
            </span>
          </li>
        );
      })}
    </ol>
  );
}

export function CancelWorkflow({ instance }: { instance: { id: string } }) {
  return (
    <Fold title="Cancel this workflow">
      <ApiForm method="POST" path={`/workflow-instances/${instance.id}/cancel`} submit="Cancel the workflow" done="The workflow is cancelled.">
        <FormField>
          Why
          <Textarea name="reason" required rows={2} maxLength={2000} />
        </FormField>
        <p>It ends without a result. The history stays, and a workflow can be started again.</p>
      </ApiForm>
    </Fold>
  );
}

/** Lets somebody else do a task. */
export function GiveTask({ task, goTo }: { task: string; goTo?: string }) {
  return (
    <ApiForm method="POST" path={`/workflow-tasks/${task}/reassign`} submit="Give the task" done="Somebody else has the task now." goTo={goTo}>
      <PersonField label="Who does it instead" />
      <FormField>
        Comment (optional)
        <Textarea name="comment" data-as="text" rows={2} maxLength={2000} />
      </FormField>
      <p>They get a message and can see the document until the workflow ends.</p>
    </ApiForm>
  );
}
