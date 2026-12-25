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
  template: { id: string; name: string; version: number; latest: number; fields?: Field[] } | null;
  tags: Named[];
  fields?: Values; // these two only for a single document
  references?: Record<string, string>; // names by ID
  can_edit: boolean;
  can_manage: boolean;
};

export type Named = { id: string; name: string };

export type FieldType =
  | "text" | "textarea" | "number" | "decimal" | "currency" | "date" | "datetime"
  | "select" | "multi_select" | "checkbox" | "user" | "department" | "group" | "document";

export type Field = {
  key: string;
  label: string;
  type: FieldType;
  help?: string;
  required?: boolean;
  options?: string[];
  max_length?: number;
  pattern?: string;
  min?: string;
  max?: string;
  decimals?: number;
  currency?: string;
  default?: Value;
  show_if?: { field: string; is: string[] };
};

export type Value = string | number | boolean | string[] | null;
export type Values = Record<string, Value>;

export type Definition = {
  description: string;
  classification: Document["classification"];
  tags: string[];
  fields: Field[];
};

export type Template = {
  id: string;
  name: string;
  code: string | null;
  active: boolean;
  version: number | null; // null: never published
  has_draft: boolean;
  revision: number;
  updated_at: string;
  definition: Definition | null; // the published version
  // Only for a single template, and for people who manage them.
  draft?: Definition;
  versions?: { number: number; published_at: string; published_by: string }[];
  suggested_tags?: Named[];
  keys?: Record<string, FieldType>;
};

export type Tag = {
  id: string;
  name: string;
  synonyms: string[];
  department: Named | null;
  restricted: boolean;
  active: boolean;
  can_manage: boolean;
  documents: number | null; // null: only people who manage it know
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
