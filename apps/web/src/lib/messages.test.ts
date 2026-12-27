import { expect, it } from "vitest";
import { news, place, subject } from "./messages";
import type { Message } from "./types";

const message = (change: Partial<Message>): Message => ({
  id: "m", kind: "task", created_at: "", unread: true, current: true, document: { id: "d", number: "1", title: "Lease" }, instance_id: "i", request_id: null, workflow: "Release", state: "running", step: "Legal check", due_at: null,
  task: { kind: "approve", escalated: false, for: null }, from: null, comments: 0, ...change,
});

it("says what there is to do and what has happened", () => {
  const ada = { id: "u", name: "Ada" };
  expect(news(message({}))).toBe("Approve: Legal check");
  expect(news(message({ current: false }))).toBe("Approve: Legal check (settled)");
  expect(news(message({ task: { kind: "review", escalated: false, for: ada } }))).toBe("Review: Legal check, instead of Ada");
  expect(news(message({ task: { kind: "review", escalated: false, for: ada }, from: ada }))).toBe("Review: Legal check, given to you by Ada");
  expect(news(message({ task: { kind: "approve", escalated: true, for: null } }))).toBe("Approve: Legal check, because others have not answered in time");
  expect(news(message({ task: { kind: "correct", escalated: false, for: null }, step: "" }))).toBe("Correct the document");
  expect(news(message({ kind: "overdue" }))).toBe("Overdue: Approve: Legal check");
  expect(news(message({ kind: "overdue", task: null }))).toBe("An answer is overdue in “Legal check”");
  expect(news(message({ kind: "stuck", task: null }))).toBe("Nobody was found for “Legal check”. Please add somebody");
  expect(news(message({ kind: "stuck", task: null, current: false }))).toBe("Nobody was found for “Legal check” (settled)");
  expect(news(message({ kind: "finished", task: null, step: "", state: "rejected" }))).toBe("The workflow has ended: rejected");
  const comment = { kind: "comment", task: null, step: "", state: "", instance_id: null } as const;
  expect(news(message({ ...comment, from: ada, comments: 1 }))).toBe("Comment by Ada");
  expect(news(message({ ...comment, from: ada, comments: 3 }))).toBe("3 comments, the first by Ada");
  expect(news(message({ ...comment, current: false }))).toBe("Comments (removed)");
  expect(news(message({ ...comment, document: null }))).toBe("Comments");
  const shared = { kind: "shared", task: null, step: "", state: "", instance_id: null, from: ada } as const;
  expect(news(message(shared))).toBe("Shared with you by Ada");
  expect(news(message({ ...shared, current: false }))).toBe("Shared with you by Ada (not any more)");
  expect(place(message(shared))).toBe("/documents/d");
});

it("leads to where something can be done", () => {
  expect(place(message({}))).toBe("/documents/d");
  expect(place(message({ kind: "stuck" }))).toBe("/workflows/i");
  expect(place(message({ kind: "comment" }))).toBe("/documents/d#comments");
  expect(place(message({ document: null }))).toBeNull();
});

it("speaks about several documents without naming them", () => {
  const ada = { id: "u", name: "Ada" };
  const several = (change: Partial<Message>) => {
    const m = message({ document: null, instance_id: null, workflow: "", state: "", step: "", task: null, ...change });
    return [subject(m), news(m), place(m)];
  };
  expect(subject(message({}))).toBe("Lease");
  expect(subject(message({ document: null }))).toBe("A document that you can no longer see");
  expect(several({ kind: "ending" })).toEqual(["Retention periods that end soon", "Nothing is deleted by itself. Look at them in time", "/documents?place=ending"]);
  expect(several({ kind: "ending_own" })[2]).toBe("/documents?place=my-ending");
  expect(several({ kind: "destruction", request_id: "q", state: "open", from: ada })).toEqual(["Request to destroy documents", "Ada asks for approval", "/retention/destruction/q"]);
  expect(several({ kind: "destruction", request_id: "q", state: "approved", current: false })[1]).toBe("Somebody asked for approval (settled)");
  expect(several({ kind: "destruction_answer", request_id: "q", state: "cancelled", from: ada })).toEqual(["Request to destroy documents", "Stopped by Ada", "/retention/destruction/q"]);
  expect(several({ kind: "destruction_answer", state: "approved" })).toEqual(["Request to destroy documents", "Approved", null]);
  expect(several({ kind: "destruction_own" })).toEqual(["Your documents that will be destroyed", "Somebody has approved it. Say in time if one of them is still needed", "/documents?place=my-destruction"]);
  expect(several({ kind: "destruction_own", current: false })[1]).toBe("Settled");
});
