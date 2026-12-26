import { expect, it } from "vitest";
import { between, later, steps, unbroken } from "./chart";
import { size } from "./storage";

it("draws lines at round sizes", () => {
  const lines = (highest: number) => steps(highest).map(size).join(", ");
  expect(lines(0)).toBe("0 bytes, 1 byte");
  expect(lines(3.4 * 2 ** 30)).toBe("0 bytes, 1 GB, 2 GB, 3 GB, 4 GB");
  expect(lines(700 * 2 ** 20)).toBe("0 bytes, 200 MB, 400 MB, 600 MB, 800 MB");
  expect(lines(1.1 * 2 ** 40)).toBe("0 bytes, 512 GB, 1 TB, 1.5 TB");
  expect(lines(1000 * 2 ** 20)).toBe("0 bytes, 256 MB, 512 MB, 768 MB, 1 GB");
  for (const highest of [0, 1, 5, 1023, 1024, 1025, 99_999, 2 ** 30 - 1, 2 ** 30, 7e12, 9e17]) {
    const all = steps(highest);
    expect(all.at(-1)).toBeGreaterThanOrEqual(highest);
    expect(all.length).toBeLessThanOrEqual(6);
  }
});

it("counts days across months and clock changes", () => {
  expect(between("2026-02-27", "2026-03-01")).toBe(2);
  expect(later("2026-03-28", 2)).toBe("2026-03-30");
  expect(later("2026-01-01", -1)).toBe("2025-12-31");
});

it("leaves out what was not measured", () => {
  const days = ["2026-12-01", "2026-12-02", "2026-12-04"].map((day) => ({ day }));
  expect(unbroken(days).map((part) => part.length)).toEqual([2, 1]);
  expect(unbroken([])).toEqual([]);
});
