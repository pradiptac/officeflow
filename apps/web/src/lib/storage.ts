import type { Storage } from "./types";

/** A size for people. 1 GB is 1024 MB, as for the quota. */
export function size(bytes: number): string {
  const units = ["bytes", "KB", "MB", "GB", "TB"];
  let unit = 0;
  while (bytes >= 1024 && unit < units.length - 1) {
    bytes /= 1024;
    unit++;
  }
  // Rounded down, so that nearly full never looks like full.
  const shown = unit === 0 || bytes >= 100 ? Math.floor(bytes) : Math.floor(bytes * 10) / 10;
  return `${shown} ${unit === 0 && shown === 1 ? "byte" : units[unit]}`;
}

export const used = (s: Storage) => s.stored + s.uploading + s.locked;

export const almostFull = (s: Storage) => s.connected && used(s) >= s.quota * 0.9;

/** What an administrator should know without looking for it. */
export function notices(s: Storage): string[] {
  const count = (n: number, one: string, many: string) => (n === 1 ? one : `${n} ${many}`);
  return [
    ...(s.damaged_total > 0 ? [count(s.damaged_total, "1 stored file is damaged.", "stored files are damaged.")] : []),
    ...(s.infected_total > 0 ? [count(s.infected_total, "1 infected file was stopped.", "infected files were stopped.")] : []),
    ...(almostFull(s) ? ["The storage is almost full."] : []),
  ];
}
