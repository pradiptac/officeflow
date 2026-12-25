import "server-only";
import { load, loadAll } from "./api";
import { inTreeOrder } from "./tree";
import type { Department, Group } from "./types";

/** The departments and groups that fields of a template can point to. */
export async function loadPlaces() {
  const [{ departments }, groups] = await Promise.all([load<{ departments: Department[] }>("/departments"), loadAll<"groups", Group>("/groups", "groups")]);
  return { departments: inTreeOrder(departments).map(({ id, path }) => ({ id, path })), groups: groups.map(({ id, name }) => ({ id, name })) };
}
