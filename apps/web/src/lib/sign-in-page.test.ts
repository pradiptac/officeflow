import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { expect, test } from "vitest";

// The sign-in pages belong to Keycloak, but they must look like ours.
const theme = "../../deployments/keycloak/dms/login";
const css = readFileSync(`${theme}/resources/css/dms.css`, "utf8");
const colours = (text: string) => new Map([...text.matchAll(/--([a-z-]+): (light-dark\([^)]*\))/g)].map(([, name, value]) => [name, value]));

test("the sign-in pages have the colours of the DMS", () => {
  const ours = colours(readFileSync("src/app/globals.css", "utf8"));
  const theirs = colours(css);
  expect(theirs.size).toBeGreaterThan(8);
  for (const [name, value] of theirs) {
    expect(value, name).toBe(ours.get(name));
  }
});

test("browsers get the newest style", () => {
  const number = createHash("sha256").update(css).digest("hex").slice(0, 8);
  expect(readFileSync(`${theme}/theme.properties`, "utf8")).toContain(`css/dms.css?v=${number}`);
});
