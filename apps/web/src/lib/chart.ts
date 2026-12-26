/** Values for the lines behind a chart of sizes, from 0 to a round number above the highest one. */
export function steps(highest: number): number[] {
  let unit = 1;
  while (highest >= unit * 1024 && unit < 1024 ** 4) {
    unit *= 1024;
  }
  const most = Math.max(highest / unit, 1);
  const ten = 10 ** Math.floor(Math.log10(most / 2));
  const round = [1, 2, 5, 10].map((n) => n * ten).find((n) => most / n <= 4) ?? 10 * ten;
  const step = most > 800 && most < 1024 ? 256 : unit === 1 ? Math.max(1, round) : round; // the next unit begins at 1024, and half a byte is nothing
  return Array.from({ length: Math.ceil(most / step - 1e-9) + 1 }, (_, i) => Math.round(i * step * unit));
}

const oneDay = 24 * 60 * 60 * 1000;

/** How many days lie between two such as 2026-12-26. */
export const between = (from: string, to: string) => Math.round((Date.parse(to) - Date.parse(from)) / oneDay);
export const later = (day: string, days: number) => new Date(Date.parse(day) + days * oneDay).toISOString().slice(0, 10);

/** Cuts a list into parts without a missing day, so that no line pretends to know one. */
export function unbroken<T extends { day: string }>(days: T[]): T[][] {
  const parts: T[][] = [];
  for (const d of days) {
    const part = parts.at(-1);
    const last = part?.at(-1);
    if (part && last && between(last.day, d.day) === 1) {
      part.push(d);
    } else {
      parts.push([d]);
    }
  }
  return parts;
}
