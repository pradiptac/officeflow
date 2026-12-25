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
  code: string | null;
  managers: string[];
  members: number;
  can_manage: boolean;
  can_create: boolean;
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

export type Version = {
  number: number;
  name: string;
  size: number;
  media_type: string;
  preview: "image" | "pdf" | "text" | "";
  comment: string;
  created_by: { id: string; name: string };
  created_at: string;
};

export type Document = {
  id: string;
  number: string;
  title: string;
  description: string;
  classification: "internal" | "confidential";
  department: { id: string; name: string } | null;
  owner: { id: string; name: string };
  created_at: string;
  updated_at: string;
  deleted_at: string | null;
  revision: number;
  version: Version;
  can_edit: boolean;
  can_manage: boolean;
};

export type Share = {
  id: string;
  kind: "user" | "group" | "department";
  with: { id: string; name: string };
  can_edit: boolean;
  expires_at: string | null;
  created_by: { id: string; name: string };
  created_at: string;
};

export type Upload = {
  id: string;
  name: string;
  size: number;
  state: "waiting" | "checking" | "stored" | "infected" | "failed" | "expired";
  reason: string;
  created_at: string;
  document_id: string | null;
};

export type DocumentSettings = {
  company_code: string;
  number_format: string;
  time_zone: string;
  financial_year_start: number;
  example: string;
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
