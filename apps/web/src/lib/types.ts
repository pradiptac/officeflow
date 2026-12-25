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

export type Storage = {
  connected: boolean;
  quota: number;
  max_file_size: number;
  files: number;
  stored: number;
  uploading: number;
  locked: number;
  check: { finished_at: string; complete: boolean } | null;
  infected: { id: string; name: string; malware: string; user: string; found_at: string; deleted_at: string }[];
  infected_total: number;
  damaged: { file_id: string; name: string; problem: "missing" | "changed"; user: string; found_at: string }[];
  damaged_total: number;
};
