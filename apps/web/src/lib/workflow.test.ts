import { expect, it } from "vitest";
import type { InstanceDetails, StepRecord, Workflow, WorkflowEvent } from "./types";
import { instanceMarks, isLate, list, mark, progress, request, sentence, usableFor } from "./workflow";

const workflow: InstanceDetails["workflow"] = {
  description: "",
  template_id: null,
  archive: false,
  steps: [
    { key: "check", name: "Check", type: "review", mode: "any" },
    { key: "way", name: "Amount", type: "choice", branches: [{ name: "Large", steps: [{ key: "boss", name: "Boss", type: "approval", mode: "quorum", quorum: 2 }] }, { name: "Otherwise", steps: [] }] },
    { key: "both", name: "Both", type: "parallel", branches: [{ name: "A", steps: [{ key: "a", name: "A1", type: "wait" }] }, { name: "B", steps: [] }] },
  ],
};
const record = (key: string, state: StepRecord["state"], way: number | null = null): StepRecord => ({ id: `${key} ${state}`, round: 1, key, name: key, type: "review", state, way, missing: 0, due_at: null, started_at: "", ended_at: null, tasks: [] });
const short = (steps: ReturnType<typeof progress>): string => steps.map((s) => `${s.key}:${s.state}${s.ways.length > 0 ? `(${s.ways.map((w) => `${w.name} ${short(w.steps)}`.trim()).join("|")})` : ""}`).join(" ");

it("shows the progress of every step", () => {
  const shown = (state: InstanceDetails["state"], ...steps: StepRecord[]) => short(progress({ workflow, steps, state }));
  expect(shown("running", record("check", "active"))).toBe("check:active way:ahead(Large boss:ahead|Otherwise) both:ahead(A a:ahead|B)");
  expect(shown("running", record("check", "done"), record("way", "active", 0), record("boss", "active"))).toBe("check:done way:active(Large boss:active) both:ahead(A a:ahead|B)");
  expect(shown("running", record("check", "done"), record("way", "done", 1), record("both", "active"), record("a", "active"))).toBe("check:done way:done(Otherwise) both:active(A a:active|B)");
  // Sent back: what was undone comes again.
  expect(shown("running", record("check", "stopped"), record("way", "stopped", 0), record("boss", "refused"), record("check", "active"))).toBe("check:active way:ahead(Large boss:refused|Otherwise) both:ahead(A a:ahead|B)");
  expect(shown("rejected", record("check", "refused"))).toBe("check:refused way:skipped(Large boss:skipped|Otherwise) both:skipped(A a:skipped|B)");
  expect(shown("cancelled", record("check", "done"), record("way", "stopped", 0), record("boss", "stopped"))).toBe("check:done way:stopped(Large boss:stopped) both:skipped(A a:skipped|B)");
  expect(progress({ workflow, steps: [], state: "running" })[1]?.ways[0]?.steps[0]?.what).toBe("Approval, 2 have to agree");
});

const names = { u1: "Ada", u2: "Bob", u3: "Cleo" };
const say = (kind: string, step: string, details: WorkflowEvent["details"], actor = true) => sentence({ at: "", actor: actor ? { id: "u1", name: "Ada" } : null, kind, step, details }, { workflow, names });

it("tells the history in sentences", () => {
  expect(say("started", "", { version: 2 }).text).toBe("Ada started the workflow for version 2 of the document.");
  expect(say("step_started", "check", { people: [{ user: "u2", for: "u2" }, { user: "u1", for: "u3" }], due: "2027-01-01T10:00:00Z" })).toEqual({ text: "“Check” began. Asked: Bob and Ada instead of Cleo. Due on", date: "2027-01-01T10:00:00Z" });
  expect(say("step_started", "boss", { people: null, missing: 1 }).text).toBe("“Boss” began. Nobody was found, so somebody is needed.");
  expect(say("step_started", "boss", { people: [{ user: "u2", for: "u2" }], missing: 1 }).text).toBe("“Boss” began. Asked: Bob. More people are needed.");
  expect(say("way_chosen", "way", { way: "Large" }).text).toBe("“Amount” was decided by the document: “Large”.");
  expect(say("waiting", "a", { until: "2027-01-01" })).toEqual({ text: "“A1” began. The workflow waits until", date: "2027-01-01" });
  expect(say("task_approved", "boss", { comment: "", version: 1 })).toEqual({ text: "Ada approved “Boss”.", comment: undefined });
  expect(say("task_rejected", "boss", { comment: "Too much", for: "u3" })).toEqual({ text: "Ada rejected the document in “Boss” instead of Cleo.", comment: "Too much" });
  expect(say("sent_back", "boss", { to: "author", user: "u3" }).text).toBe("The document went back to Cleo for corrections.");
  expect(say("sent_back", "boss", { to: "check" }).text).toBe("The workflow went back to “Check”.");
  expect(say("escalated", "boss", { people: [{ user: "u2", for: "u2" }] }, false).text).toBe("“Boss” is overdue. Now one of these people decides: Bob.");
  expect(say("reassigned", "", { from: "u2", user: "u3", for: "u2", comment: "Holiday" })).toEqual({ text: "Ada gave the task of Bob to Cleo.", comment: "Holiday" });
  expect(say("reassigned", "check", { from: "u2", user: "u9" }).text).toBe("Ada gave the task of Bob in “Check” to somebody.");
  expect(say("reassigned", "check", { from: "u1", user: "u2" }).text).toBe("Ada gave their task in “Check” to Bob.");
  expect(say("finished", "", { state: "approved", version: 3 }).text).toBe("The workflow ended: approved, version 3 of the document.");
  for (const kind of ["wait_over", "task_reviewed", "task_returned", "task_corrected", "step_done", "overdue", "person_added", "cancelled"]) {
    expect(say(kind, "check", {}).text).not.toBe(`Ada: ${kind}`); // all kinds have words
  }
});

it("offers only workflows that fit the document", () => {
  const one = (id: string, template_id: string | null): Workflow => ({ id, name: id, active: true, version: 1, has_draft: false, revision: 1, definition: { description: "", template_id, archive: id === "bills", steps: [] } });
  const all = [one("any", null), one("bills", "t1"), one("other", "t2"), { ...one("draft", null), definition: null }];
  expect(usableFor(all, "t1")).toEqual([{ id: "any", name: "any", description: "", archive: false }, { id: "bills", name: "bills", description: "", archive: true }]);
  expect(usableFor(all, undefined).map((w) => w.id)).toEqual(["any"]);
});

it("marks documents and workflows", () => {
  expect(mark(null, 1)).toBeNull();
  expect(mark({ state: "running", document_version: 1 }, 1)).toBe("In a workflow");
  expect(mark({ state: "returned", document_version: 1 }, 2)).toBe("Waiting for corrections");
  expect(mark({ state: "approved", document_version: 1 }, 1)).toBe("Approved");
  expect(mark({ state: "approved", document_version: 1 }, 2)).toBeNull(); // nobody has approved the new version
  expect(mark({ state: "rejected", document_version: 1 }, 1)).toBeNull();
  expect(instanceMarks({ state: "running", overdue: true, needs_help: true }).map((m) => m.text)).toEqual(["Running", "Overdue", "Needs help"]);
  expect([isLate(null), isLate("2026-01-01T00:00:00Z", Date.parse("2026-01-01T00:00:00Z")), isLate("2026-01-02T00:00:00Z", Date.parse("2026-01-01T00:00:00Z"))]).toEqual([false, true, false]);
  expect(request({ kind: "correct", step: "" })).toBe("Correct the document");
  expect(request({ kind: "review", step: "Law" })).toBe("Review: Law");
  expect([list([]), list(["a"]), list(["a", "b", "c"])]).toEqual(["", "a", "a, b and c"]);
});
