import { expect, it } from "vitest";
import { branch, inTreeOrder, wayTo } from "./tree";

const d = (id: string, parent_id: string | null) => ({ id, parent_id, name: id.toUpperCase(), code: null, managers: [], members: 0, can_manage: false, can_create: false, retention_policy_id: null, can_set_retention: false });
const nodes = inTreeOrder([d("a", null), d("a1", "a"), d("a2", "a"), d("a1x", "a1"), d("b", null)]);

it("puts each department before those below it", () => {
  expect(nodes.map((n) => [n.id, n.depth])).toEqual([["a", 0], ["a1", 1], ["a1x", 2], ["a2", 1], ["b", 0]]);
  expect(nodes[2]?.path).toBe("A / A1 / A1X");
});

it("finds a whole branch", () => {
  expect([...branch(nodes, "a1")]).toEqual(["a1", "a1x"]);
  expect([...branch(nodes, "b")]).toEqual(["b"]);
});

it("knows the way to a folder", () => {
  expect(wayTo(nodes, "a1x").map((n) => n.name)).toEqual(["A", "A1", "A1X"]);
  expect(wayTo(nodes, "gone")).toEqual([]);
});
