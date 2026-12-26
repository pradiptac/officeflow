import { expect, it } from "vitest";
import { fate, progress, since } from "./destruction";

it("says what happens to a document", () => {
  expect(fate({ state: "waiting", problem: "" }, "open")).toBe("Waits for approval");
  expect(fate({ state: "waiting", problem: "" }, "approved")).toBe("Will be destroyed");
  expect(fate({ state: "waiting", problem: "LEGAL_HOLD" }, "approved")).toBe("Would be kept, because it is under a legal hold");
  expect(fate({ state: "kept", problem: "CANCELLED" }, "cancelled")).toBe("Kept, because the destruction was stopped");
  expect(fate({ state: "destroying", problem: "" }, "approved")).toBe("Is being destroyed");
  expect(fate({ state: "destroyed", problem: "" }, "approved")).toBe("Destroyed");
});

it("sums up a request", () => {
  expect(progress({ state: "open", documents: 3, destroyed: 0, kept: 0 })).toBe("Waits for approval");
  expect(progress({ state: "approved", documents: 3, destroyed: 0, kept: 1 })).toBe("Approved");
  expect(progress({ state: "approved", documents: 3, destroyed: 0, kept: 3 })).toBe("Everything was kept");
  expect(progress({ state: "approved", documents: 3, destroyed: 1, kept: 1 })).toBe("1 of 3 destroyed, 1 kept");
  expect(progress({ state: "approved", documents: 3, destroyed: 3, kept: 0 })).toBe("Destroyed");
  expect(progress({ state: "cancelled", documents: 3, destroyed: 0, kept: 3 })).toBe("Stopped");
  expect(progress({ state: "cancelled", documents: 3, destroyed: 2, kept: 1 })).toBe("Stopped, 2 destroyed before");
});

it("says why a document can be destroyed", () => {
  const rule = { id: "r", name: "R", starts: "registered", forever: false, begins_on: "2020-01-01", ends_on: "2021-01-01", over: true } as const;
  expect(since({ deleted_at: "2026-01-01T10:00:00Z", retention: rule })).toEqual({ text: "Kept until", day: "2021-01-01T00:00:00" });
  expect(since({ deleted_at: "2026-01-01T10:00:00Z", retention: null })).toEqual({ text: "In the trash since", day: "2026-01-01T10:00:00Z" });
});
