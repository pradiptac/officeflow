import { expect, test } from "vitest";
import { notices, size } from "./storage";
import type { Storage } from "./types";

test("sizes are readable and never rounded up", () => {
  expect([0, 1, 1023, 1024, 1536, 10 * 1024 ** 3, 10 * 1024 ** 3 - 1, 5 * 1024 ** 5].map(size)).toEqual([
    "0 bytes", "1 byte", "1023 bytes", "1 KB", "1.5 KB", "10 GB", "9.9 GB", "5120 TB",
  ]);
});

test("notices only when there is something to know", () => {
  const fine: Storage = {
    connected: true, quota: 100, max_file_size: 1, files: 1, stored: 80, uploading: 9, locked: 0,
    check: null, infected: [], infected_total: 0, damaged: [], damaged_total: 0,
  };
  expect(notices(fine)).toEqual([]);
  expect(notices({ ...fine, connected: false, quota: 0, stored: 0, uploading: 0 })).toEqual([]);
  expect(notices({ ...fine, locked: 1, infected_total: 1, damaged_total: 2 })).toEqual([
    "2 stored files are damaged.", "1 infected file was stopped.", "The storage is almost full.",
  ]);
});
