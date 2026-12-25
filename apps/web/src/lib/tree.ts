import type { Department } from "./types";

export type Node = Department & { depth: number; path: string };

/** Puts departments in the order of the tree: each one is followed by those below it. */
export function inTreeOrder(departments: Department[]): Node[] {
  const below = Map.groupBy(departments, (d) => d.parent_id);
  const nodes: Node[] = [];
  const visit = (parent: string | null, depth: number, path: string) => {
    for (const d of below.get(parent) ?? []) {
      const own = path ? `${path} / ${d.name}` : d.name;
      nodes.push({ ...d, depth, path: own });
      visit(d.id, depth + 1, own);
    }
  };
  visit(null, 0, "");
  return nodes;
}

/** The department itself and everything below it. */
export function branch(nodes: Node[], id: string): Set<string> {
  const ids = new Set([id]);
  for (const n of nodes) {
    if (n.parent_id && ids.has(n.parent_id)) {
      ids.add(n.id); // parents come first
    }
  }
  return ids;
}
