// The answers of the DMS API, see services/dms/api/openapi/openapi.yaml.

export type Me = {
  user: { id: string; email: string; name: string };
  tenant: { slug: string; name: string };
  permissions: string[];
};

export type Page<K extends string, T> = Record<K, T[]> & { next_cursor: string | null };

export type User = { id: string; email: string; name: string; status: "invited" | "active" | "disabled" };

export type Department = {
  id: string;
  parent_id: string | null;
  name: string;
  managers: string[];
  members: number;
  can_manage: boolean;
};

export type Group = { id: string; name: string; members: number };

export type Role = { id: string; name: string; administrator: boolean; permissions: string[] };

export type Grant = {
  id: string;
  user_name: string | null;
  group_name: string | null;
  department_name: string | null;
  effect: "allow" | "deny";
  expires_at: string | null;
};
