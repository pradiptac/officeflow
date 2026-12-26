import { readFileSync } from "node:fs";
import { describe, expect, test } from "vitest";

const css = readFileSync("src/app/globals.css", "utf8");
const colours = Object.fromEntries([...css.matchAll(/--([a-z-]+): light-dark\((#[0-9a-f]{6}), (#[0-9a-f]{6})\)/g)].map(([, name, ...both]) => [name, both as [string, string]]));

const channels = (hex: string) => [1, 3, 5].map((at) => parseInt(hex.slice(at, at + 2), 16) / 255);
const lightness = (rgb: number[]) => rgb.map((c) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4)).reduce((sum, c, i) => sum + c * [0.2126, 0.7152, 0.0722][i]!, 0);
const contrast = (a: number[], b: number[]) => {
  const [low, high] = [lightness(a), lightness(b)].sort((x, y) => x - y) as [number, number];
  return (high + 0.05) / (low + 0.05);
};
const pick = (name: string, mode: number) => channels(colours[name]![mode]!);
/** One colour thinly over another, as in the badges. */
const over = (top: number[], below: number[], part: number) => top.map((c, i) => c * part + below[i]! * (1 - part));

const surfaces = ["background", "card", "popover", "muted", "sidebar"];

describe.each([["light", 0], ["dark", 1]] as const)("%s colours", (_, mode) => {
  // WCAG 2.2 asks for 4.5 : 1 for text, and 3 : 1 for the edges of controls.
  test.each(["foreground", "muted-foreground", "primary", "destructive", "success", "warning"])("%s can be read everywhere", (text) => {
    for (const surface of surfaces) {
      expect(contrast(pick(text, mode), pick(surface, mode)), surface).toBeGreaterThanOrEqual(4.5);
    }
  });

  test.each([["primary-foreground", "primary"], ["destructive-foreground", "destructive"], ["accent-foreground", "accent"], ["foreground", "accent"], ["foreground", "marker"]])("%s can be read on %s", (text, surface) => {
    expect(contrast(pick(text, mode), pick(surface, mode))).toBeGreaterThanOrEqual(4.5);
  });

  test.each([["primary", 0.12], ["success", 0.12], ["warning", 0.12], ["destructive", 0.12]])("%s can be read on its badge", (tone, part) => {
    for (const surface of ["card", "background"]) {
      expect(contrast(pick(tone, mode), over(pick(tone, mode), pick(surface, mode), mode === 0 ? 0.08 : part)), surface).toBeGreaterThanOrEqual(4.5);
    }
  });

  test("the edges of fields can be seen", () => {
    for (const surface of ["card", "background"]) {
      expect(contrast(pick("input", mode), pick(surface, mode)), surface).toBeGreaterThanOrEqual(3);
    }
  });
});
