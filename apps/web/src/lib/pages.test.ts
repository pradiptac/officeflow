import { describe, expect, it } from "vitest";
import { missingPages, nextLook } from "./pages";
import type { FilePages } from "./types";

const pages: FilePages = { state: "ready", pages: 3, ready: 3, incomplete: false, problem: "" };

describe("missingPages", () => {
  it("says nothing while everything is fine", () => {
    expect(missingPages(pages)).toBeNull();
    expect(missingPages({ ...pages, state: "waiting", pages: null, ready: 0 })).toBeNull();
  });
  it("says why pages are missing, and which", () => {
    expect(missingPages({ ...pages, state: "failed", pages: null, ready: 0, problem: "HAS_PASSWORD" })).toBe("The file is protected with a password, so the pages cannot be shown.");
    expect(missingPages({ ...pages, state: "failed", ready: 2, problem: "CANNOT_BE_READ" })).toBe("The file is damaged, so the pages after page 2 cannot be shown.");
    expect(missingPages({ ...pages, state: "failed", ready: 0, problem: "DRAWING_STOPPED" })).toBe("At the moment the pages cannot be shown. Try again in an hour.");
    expect(missingPages({ ...pages, pages: 1200, ready: 1000, incomplete: true })).toBe("Only the first 1000 of 1200 pages are shown.");
  });
});

describe("nextLook", () => {
  it("asks less often after a while", () => {
    expect(nextLook(0)).toBe(500);
    expect(nextLook(20)).toBe(5000);
  });
});
