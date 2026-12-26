import { conditionsText, describe, type EditingStep, type Names } from "@/lib/workflow-draft";
import type { Step } from "@/lib/types";
import { what } from "@/lib/workflow";
import styles from "./ui.module.css";
import { buttonVariants } from "./ui/button";
import { Badge } from "./ui/badge";
import { Hint } from "./ui/field";

/** What the editor adds to the drawing. Its steps stand in the same order as those that are drawn. */
export type PlanEditing = {
  steps: EditingStep[];
  selected: number | null;
  onSelect: (uid: number) => void;
  onInsert?: (way: number | null, at: number) => void; // not if there are too many steps
  incomplete: (step: EditingStep) => boolean;
};

/** A workflow from the first step to the last, with its ways side by side. */
export function WorkflowPlan({ steps, names, editing }: { steps: Step[]; names: Names; editing?: PlanEditing }) {
  const all = new Map<string, string>();
  const collect = (row: Step[]) => row.forEach((s) => (all.set(s.key, s.name), s.branches?.forEach((b) => collect(b.steps))));
  collect(steps);
  return (
    <div className={styles.plan}>
      <p className={styles.end}>Start</p>
      <Row steps={steps} names={names} nameOf={(key) => all.get(key) ?? key} editing={editing} way={null} />
      <p className={styles.end}>End</p>
    </div>
  );
}

type RowProps = { steps: Step[]; names: Names; nameOf: (key: string) => string; editing?: PlanEditing; way: number | null; wayName?: string };

function Row({ steps, names, nameOf, editing, way, wayName }: RowProps) {
  const add = (at: number, label: string, text: string) => (
    <span className={styles.link}>
      {editing?.onInsert && <button type="button" className={at < steps.length ? styles.plus : buttonVariants({ variant: "dashed", size: "sm" })} aria-label={label} onClick={() => editing.onInsert?.(way, at)}>{text}</button>}
    </span>
  );
  return (
    <ol className={styles.track}>
      {steps.map((s, i) => {
        const draft = editing?.steps[i];
        const content = (
          <>
            <strong>{s.name || "New step"}</strong>
            <small>{what(s)}</small>
            {describe(s, names, nameOf).map((line) => <small key={line}>{line}</small>)}
            {draft && editing?.incomplete(draft) && <Badge tone="bad">Not finished</Badge>}
          </>
        );
        return (
          <li key={draft?.uid ?? s.key}>
            {add(i, `Add a step before “${s.name || "New step"}”`, "+")}
            {draft ? (
              <button type="button" className={styles.node} aria-pressed={draft.uid === editing!.selected} onClick={() => editing!.onSelect(draft.uid)}>{content}</button>
            ) : (
              <div className={styles.node}>{content}</div>
            )}
            {s.branches && (
              <>
                <span className={styles.link} />
                <div className={styles.branches}>
                  {s.branches.map((b, j) => {
                    const other = s.type === "choice" && j === s.branches!.length - 1;
                    const inside = draft?.ways[j];
                    return (
                      <div key={inside?.uid ?? j} className={styles.branch} role="group" aria-label={b.name || "New way"}>
                        <p>{b.name || "New way"}</p>
                        {s.type === "choice" && <Hint>{other ? "For all other documents" : conditionsText(b.if ?? [], names)}</Hint>}
                        {!editing && b.steps.length === 0 && <Hint>Nothing to do.</Hint>}
                        <Row steps={b.steps} names={names} nameOf={nameOf} editing={editing && { ...editing, steps: inside!.steps }} way={inside?.uid ?? null} wayName={b.name || "New way"} />
                      </div>
                    );
                  })}
                </div>
              </>
            )}
          </li>
        );
      })}
      {(editing || way === null) && <li>{add(steps.length, wayName ? `Add a step to “${wayName}”` : "Add a step", "Add a step")}</li>}
    </ol>
  );
}
