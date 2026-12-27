import { globSync, readFileSync } from "node:fs";
import { expect, test } from "vitest";

// docs/FEATURES.md must always say what the website can do. Its two tables can be compared.
const rows = new Map([...readFileSync("../../docs/FEATURES.md", "utf8").matchAll(/^\| `([^`]+)` \| (.+) \|$/gm)].map(([, name = "", words]) => [name, words]));

test("every page of the website is in docs/FEATURES.md", () => {
  const pages = globSync("src/app/**/page.tsx").map((file) => "/" + file.split("/").slice(2, -1).filter((part) => !part.startsWith("(")).join("/"));
  expect([...rows.keys()].filter((name) => name.startsWith("/")).sort()).toEqual(pages.sort());
});

test("every permission is in docs/FEATURES.md, in the words of the website", () => {
  const permissions = [...readFileSync("src/components/role-fields.tsx", "utf8").matchAll(/^ {2}"([a-z_]+\.[a-z_]+)": "(.+)",$/gm)].map(([, name = "", words]) => [name, words]);
  const inCode = [...readFileSync("../../services/dms/internal/access/access.go", "utf8").matchAll(/^\t[A-Z]\w+ += "([a-z_]+\.[a-z_]+)"/gm)].map(([, name]) => name);
  expect(permissions.map(([name]) => name).sort()).toEqual(inCode.sort());
  expect([...rows].filter(([name]) => !name.startsWith("/")).sort()).toEqual(permissions.sort());
});
