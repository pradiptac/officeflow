"use client";

import { useEffect, useRef, useState } from "react";
import type { Field, Named, Workflow, WorkflowDefinition } from "@/lib/types";
import { changeStep, everyStep, insertStep, missing, moveStep, newStep, placeOf, removeStep, targets, toDefinition, toDraft, withKeys, type EditingStep, type Names, type WorkflowDraft } from "@/lib/workflow-draft";
import { DraftActions, DraftStatus, useDraft } from "./draft-editor";
import type { Places } from "./field-inputs";
import { StepSettings } from "./step-settings";
import styles from "./ui.module.css";
import { WorkflowPlan } from "./workflow-plan";

const mostSteps = 50, mostRows = 5; // as in the API

const empty: WorkflowDefinition = { description: "", template_id: null, archive: false, steps: [] };

let last = 0; // never shown and never used twice, so that no input keeps what belongs to another step
const uid = () => ++last;

type Form = { name: string; draft: WorkflowDraft; people: Record<string, string> };

/** What was open stays open after saving, because the steps keep their uids. */
const start = (w: Workflow, sent?: Form): Form =>
  sent ? { ...sent, draft: { ...sent.draft, steps: withKeys(sent.draft.steps) } } : { name: w.name, draft: toDraft(w.draft ?? w.definition ?? empty, uid), people: w.names ?? {} };

type Props = Places & { workflow: Workflow; kinds: (Named & { fields: Field[] })[] };

/**
 * Builds a workflow. The plan is drawn as it runs; a click on a step opens its settings.
 * The name counts at once, the rest is a draft until it is published.
 */
export function WorkflowEditor({ workflow, kinds, departments, groups }: Props) {
  const path = `/workflow-templates/${workflow.id}`;
  const editor = useDraft(workflow, path, start);
  const { form: { name, draft, people }, edit } = editor;
  const [selected, setSelected] = useState<number | null>(null);
  const [round, setRound] = useState(0); // counts how often a step was opened
  const form = useRef<HTMLFormElement>(null);
  const panel = useRef<HTMLElement>(null);
  const plan = useRef<HTMLElement>(null);

  const names: Names = {
    people,
    groups: Object.fromEntries(groups.map((g) => [g.id, g.name])),
    departments: Object.fromEntries(departments.map((d) => [d.id, d.path])),
    fields: kinds.find((k) => k.id === draft.template)?.fields ?? [],
  };
  const all = everyStep(draft.steps);
  const back = targets(draft.steps);
  const lacks = (s: EditingStep) => missing(s, back.get(s.uid) ?? [], names.fields);
  const step = all.find((s) => s.uid === selected);
  const place = step && placeOf(draft.steps, step.uid);

  // The settings can be far away from the step, above all on a phone.
  useEffect(() => {
    if (round > 0) {
      const name = panel.current?.querySelector("input");
      (name?.value === "" ? name : panel.current?.querySelector("h2"))?.focus();
    }
  }, [round]);

  const editDraft = (change: (all: WorkflowDraft) => Partial<WorkflowDraft>) => edit((f) => ({ draft: { ...f.draft, ...change(f.draft) } }));
  const editSteps = (change: (steps: EditingStep[]) => EditingStep[]) => editDraft((d) => ({ steps: change(d.steps) }));

  function show(step: number) {
    setSelected(step);
    setRound((n) => n + 1);
  }

  function insert(way: number | null, at: number) {
    const added = newStep(uid);
    editSteps((steps) => insertStep(steps, way, at, added));
    show(added.uid);
  }

  function close() {
    const node = plan.current?.querySelector<HTMLElement>("[aria-pressed=true]");
    setSelected(null);
    node?.focus();
  }

  function remove(gone: number) {
    editSteps((steps) => removeStep(steps, gone));
    setSelected(null);
    plan.current?.focus();
  }

  /** Opens the first step that is not finished. */
  function check(): boolean {
    if (!form.current?.reportValidity()) {
      return false;
    }
    const open = all.find((s) => lacks(s));
    if (open) {
      show(open.uid);
      editor.refuse(`“${open.name || "New step"}” is not finished: ${lacks(open)}`);
    }
    return !open;
  }

  const save = (revision: number): [string, string, object] => ["PATCH", path, { revision, name, draft: toDefinition(draft) }];

  function onSubmit(event: React.SyntheticEvent<HTMLFormElement>) {
    event.preventDefault();
    if (check()) {
      void editor.run("Draft saved.", save);
    }
  }

  const problem = step && lacks(step);
  return (
    <>
      <DraftStatus editor={editor} />
      <form ref={form} onSubmit={onSubmit} className={styles.builder}>
        <div className={styles.form}>
          <label className={styles.field}>
            Name
            <input value={name} onChange={(event) => edit(() => ({ name: event.target.value }))} required maxLength={200} autoComplete="off" />
          </label>
          <label className={styles.field}>
            Description (optional)
            <textarea value={draft.description} onChange={(event) => editDraft(() => ({ description: event.target.value }))} rows={2} maxLength={1000} />
            <small className={styles.hint}>People see it when they start the workflow.</small>
          </label>
          <label className={styles.field}>
            For which documents
            <select value={draft.template} onChange={(event) => editDraft(() => ({ template: event.target.value }))}>
              <option value="">All documents</option>
              {kinds.map((k) => <option key={k.id} value={k.id}>Only with the template {k.name}</option>)}
            </select>
            <small className={styles.hint}>With a template, the workflow can use its fields: for example, a larger amount needs another signature.</small>
          </label>
          <label className={styles.check}>
            <input type="checkbox" checked={draft.archive} onChange={(event) => editDraft(() => ({ archive: event.target.checked }))} /> Archive the document when it is approved or completed
          </label>
        </div>
        <div className={styles.sheets}>
          <section ref={plan} aria-labelledby="plan" tabIndex={-1} className={styles.drawing}>
            <h2 id="plan">Plan</h2>
            <WorkflowPlan
              steps={toDefinition(draft).steps}
              names={names}
              editing={{ steps: draft.steps, selected, onSelect: show, onInsert: all.length < mostSteps ? insert : undefined, incomplete: (s) => lacks(s) !== null }}
            />
            {all.length >= mostSteps && <p className={styles.hint}>A workflow can have up to {mostSteps} steps.</p>}
          </section>
          <section ref={panel} aria-labelledby="settings" className={styles.preview}>
            <h2 id="settings" tabIndex={-1}>{step ? step.name || "New step" : "Settings of a step"}</h2>
            {step && place ? (
              <div key={step.uid} className={styles.form}>
                {problem && <p className={styles.problem}>{problem}</p>}
                <StepSettings
                  step={step}
                  back={back.get(step.uid) ?? []}
                  nested={place.depth < mostRows}
                  names={names}
                  departments={departments}
                  groups={groups}
                  uid={uid}
                  onPerson={(id, person) => edit((f) => ({ people: { ...f.people, [id]: person } }))}
                  onChange={(change) => editSteps((steps) => changeStep(steps, step.uid, change))}
                />
                <div className={styles.actions}>
                  <button type="button" className={styles.quiet} onClick={close}>Close</button>
                  {place.at > 0 && <button type="button" className={styles.quiet} onClick={() => editSteps((steps) => moveStep(steps, step.uid, -1))}>Move up</button>}
                  {place.at < place.of - 1 && <button type="button" className={styles.quiet} onClick={() => editSteps((steps) => moveStep(steps, step.uid, 1))}>Move down</button>}
                  <button type="button" className={styles.quiet} onClick={() => remove(step.uid)}>{everyStep([step]).length > 1 ? "Remove with all steps inside" : "Remove step"}</button>
                </div>
              </div>
            ) : (
              <p>{all.length === 0 ? "Add the first step to the plan." : "Choose a step in the plan to change it."}</p>
            )}
          </section>
        </div>
        <DraftActions
          editor={editor}
          save={save}
          check={check}
          effect="Workflows that are started from now on use it. Those that are running keep their version."
          off="Switched off. Nobody can start it. Workflows that are running go on."
        />
      </form>
    </>
  );
}
