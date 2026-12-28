type Member = { id: string; parent_id: string | null; name: string };

export type Node<T extends Member = Member> = T & { depth: number; path: string };

/** Puts departments or folders in the order of the tree: each one is followed by those below it. */
export function inTreeOrder<T extends Member>(all: T[]): Node<T>[] {
  const below = Map.groupBy(all, (d) => d.parent_id);
  const nodes: Node<T>[] = [];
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

/** The way from the top to one of them, itself included. */
export function wayTo<T extends Member>(all: T[], id: string): T[] {
  const way: T[] = [];
  for (let next = all.find((n) => n.id === id); next && !way.includes(next); next = all.find((n) => n.id === way[0]?.parent_id)) {
    way.unshift(next);
  }
  return way;
}

/** The department or folder itself and everything below it. */
export function branch(nodes: Node[], id: string): Set<string> {
  const ids = new Set([id]);
  for (const n of nodes) {
    if (n.parent_id && ids.has(n.parent_id)) {
      ids.add(n.id); // parents come first
    }
  }
  return ids;
}
