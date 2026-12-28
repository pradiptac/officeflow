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
  retention_policy_id: string | null;
  can_manage: boolean;
  can_create: boolean;
  can_set_retention: boolean;
};

/** Sorts documents of a department, or of the person themselves if department_id is null. */
export type Folder = { id: string; department_id: string | null; parent_id: string | null; name: string };

export type Folders = { folders: Folder[]; can_manage: boolean };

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
  pages: boolean; // whether it can be shown without giving the file away
  text: { state: "waiting" | "read" | "nothing" | "failed"; problem: string; incomplete: boolean }; // whether the search knows it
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
  folder: Named | null; // null also if the user may not see the folders there
  owner: { id: string; name: string };
  created_at: string;
  updated_at: string;
  deleted_at: string | null;
  archived_at: string | null; // then nobody edits it, whatever can_edit says
  legal_hold: boolean;
  retention: (Named & { starts: Period["starts"]; forever: boolean; begins_on: string | null; ends_on: string | null; over: boolean }) | null;
  destruction: { requested_at: string; due_at: string | null } | null; // somebody has asked for it, and with due_at another person has approved it
  revision: number;
  version: Version;
  template: { id: string; name: string; version: number; latest: number; fields?: Field[] } | null;
  tags: Named[];
  fields?: Values; // these two only for a single document
  references?: Record<string, string>; // names by ID
  workflow: { id: string; name: string; state: WorkflowState; document_version: number } | null; // the newest
  can_download: boolean; // false: only read the pages
  can_comment: boolean;
  can_edit: boolean;
  can_manage: boolean;
  can_set_retention: boolean;
};

export type Period = {
  starts: "registered" | "archived" | "field";
  template_id: string | null;
  field: string | null;
  counts_from: "day" | "year" | "financial_year";
  amount: number | null; // null: forever
  unit: "day" | "month" | "year" | null;
};

export type RetentionRule = {
  id: string;
  name: string;
  description: string;
  period: Period;
  template: Named | null;
  field_label: string | null; // null: the field no longer exists
  active: boolean;
  revision: number;
  usage?: { documents: number; departments: Named[]; templates: Named[] }; // only for a single rule
};

export type DestructionRequest = {
  id: string;
  reason: string;
  state: "open" | "approved" | "rejected" | "cancelled";
  requested_by: Named;
  requested_at: string;
  approved_by: Named | null;
  approved_at: string | null;
  due_at: string | null; // not before
  ended_by: Named | null;
  ended_at: string | null;
  end_reason: string;
  documents: number;
  destroyed: number;
  kept: number;
  can_approve: boolean;
  can_cancel: boolean;
  items?: DestructionItem[]; // only for a single request
};

/** One document of a request. Once it is destroyed, this is its certificate. */
export type DestructionItem = {
  document_id: string | null; // null: it is destroyed, or they cannot see it
  number: string;
  title: string;
  added_at: string;
  state: "waiting" | "destroying" | "destroyed" | "kept";
  problem: "" | "LEGAL_HOLD" | "IN_WORKFLOW" | "VERSION_PENDING" | "NOT_IN_TRASH" | "NOT_LONG_IN_TRASH" | "PERIOD_RUNNING" | "REJECTED" | "CANCELLED";
  rule: string | null;
  kept_until: string | null;
  versions: { number: number; size: number; sha256: string }[] | null;
  begun_at: string | null;
  ended_at: string | null;
  backups_until: string | null; // null: the operator has not said how long backups are kept
};

export type LegalHold = {
  id: string;
  name: string;
  reason: string;
  created_by: string;
  created_at: string;
  released_at: string | null;
  released_by: string;
  release_reason: string;
  documents: number;
};

/** How far the pictures of the pages are. */
export type FilePages = { state: "waiting" | "ready" | "failed"; pages: number | null; ready: number; incomplete: boolean; problem: string };

export type SearchResults = Page<"results", {
  document: Document;
  snippets: { in: "details" | "tags" | "file" | "content"; pieces: { text: string; hit: boolean }[] }[];
}>;

export type Named = { id: string; name: string };

export type AuditEvent = {
  id: string;
  occurred_at: string;
  actor: { kind: "user" | "visitor" | "operator" | "system"; id: string | null; name: string };
  action: string;
  resource: { type: string; id: string };
  document_id: string | null; // that it is about
  can_open: boolean; // this document
  outcome: "success" | "denied";
  request_id: string;
  details: Record<string, unknown> | null; // null: the reader may not know them
};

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
  workflow: string | null; // suggested when somebody starts one
  retention: string | null; // the rule for new documents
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

export type Step = {
  key: string;
  name: string;
  type: "approval" | "review" | "choice" | "parallel" | "wait";
  people?: Rule[];
  mode?: "any" | "all" | "in_order" | "quorum";
  quorum?: number;
  allow_author?: boolean;
  due_days?: number;
  escalate_to?: Rule[];
  can_reject?: boolean;
  send_back?: string; // "author" or the key of an earlier step
  branches?: { name: string; if?: Condition[]; steps: Step[] }[];
  days?: number;
  until?: string; // key of a field with a date
};

/** Finds people when a step begins. */
export type Rule = { type: "user" | "group" | "manager" | "owner" | "field"; id?: string; up?: number; field?: string };

export type Condition = {
  about: "field" | "department" | "classification";
  field?: string;
  is: "one_of" | "none_of" | "at_least" | "more_than" | "at_most" | "less_than" | "filled" | "empty";
  values?: string[];
};

export type WorkflowDefinition = { description: string; template_id: string | null; archive: boolean; steps: Step[] };

export type Workflow = {
  id: string;
  name: string;
  active: boolean;
  version: number | null; // null: never published
  has_draft: boolean;
  revision: number;
  definition: WorkflowDefinition | null; // the published version
  // Only for a single workflow, and for people who manage them.
  draft?: WorkflowDefinition;
  versions?: { number: number; published_at: string; published_by: string }[];
  names?: Record<string, string>; // of the people in it
};

export type WorkflowState = "running" | "returned" | "approved" | "completed" | "rejected" | "cancelled";

/** One workflow of one document. */
export type Instance = {
  id: string;
  name: string;
  version: number; // of the workflow
  document: { id: string; number: string; title: string };
  document_version: number;
  state: WorkflowState;
  round: number;
  started_by: Named;
  started_at: string;
  ended_at: string | null;
  overdue: boolean;
  needs_help: boolean; // cannot go on until somebody who manages workflows acts
};

export type Task = {
  id: string;
  kind: "approve" | "review" | "correct";
  user: Named;
  for: Named | null; // whom they stand in for
  state: "waiting" | "open" | "closed" | "approved" | "reviewed" | "returned" | "rejected" | "corrected";
  escalated: boolean;
  comment: string;
  created_at: string;
  ended_at: string | null;
};

export type StepRecord = {
  id: string;
  round: number;
  key: string;
  name: string;
  type: Step["type"];
  state: "active" | "done" | "refused" | "stopped";
  way: number | null; // of a choice, from 0
  missing: number;
  due_at: string | null;
  started_at: string;
  ended_at: string | null;
  tasks: Task[];
};

export type WorkflowEvent = { at: string; actor: Named | null; kind: string; step: string; details: Record<string, unknown> };

export type InstanceDetails = Instance & {
  workflow: WorkflowDefinition;
  steps: StepRecord[];
  corrections: Task[];
  events: WorkflowEvent[];
  names: Record<string, string>; // of the people in the details of the events
  can_open: boolean; // the document
  can_cancel: boolean;
  can_manage: boolean;
};

/** A task of the signed-in person. */
export type MyTask = Task & {
  instance_id: string;
  workflow: string;
  step: string; // empty: correct the document
  due_at: string | null;
  document: Instance["document"];
  can_reject: boolean;
  can_return: boolean;
};

/** Something that the signed-in person should know. */
export type Message = {
  id: string;
  kind: "task" | "overdue" | "stuck" | "finished" | "comment" | "ending" | "ending_own" | "destruction" | "destruction_answer" | "destruction_own" | "shared";
  created_at: string;
  unread: boolean;
  current: boolean; // false: it has been settled meanwhile
  document: Instance["document"] | null; // null: they can no longer see it, or it is about several
  instance_id: string | null; // null: not about a workflow
  request_id: string | null; // to destroy documents
  workflow: string;
  state: WorkflowState | DestructionRequest["state"] | "";
  step: string;
  due_at: string | null;
  task: Pick<Task, "kind" | "escalated" | "for"> | null;
  from: Named | null; // who gave them the task, or wrote the first comment
  comments: number; // until they were read, without removed ones
};

export type NotificationSettings = { email_tasks: boolean; email_results: boolean; email_comments: boolean; email_shares: boolean };

export type Absence = { deputy: Named; first_day: string; last_day: string };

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
  can_download: boolean;
  can_comment: boolean;
  can_edit: boolean;
  expires_at: string | null;
  created_by: { id: string; name: string };
  created_at: string;
};

export type Comment = {
  id: string;
  version: number;
  text: string; // empty if it was removed
  author: Named;
  created_at: string;
  removed_at: string | null;
  removed_by: Named | null;
  can_remove: boolean;
};

export type LinkSettings = { enabled: boolean; max_days: number; protected: boolean };

/** A link for people outside. Its address is only known when it is made. */
export type OutsideLink = {
  id: string;
  name: string;
  version: number | null; // null: always the newest one
  password: boolean;
  emails: string[];
  can_download: boolean;
  expires_at: string;
  max_loads: number | null;
  loads: number;
  visits: number;
  last_visit: string | null;
  created_by: { id: string; name: string };
  created_at: string;
  problem: "" | "revoked" | "expired" | "used_up" | "off" | "creator" | "trash" | "confidential";
};

export type Visit = { id: string; code: string; email: string; created_at: string; last_at: string; views: number; downloads: number };

/** What a visitor sees who has opened a link. */
export type Opened = {
  id: string;
  title: string;
  from: string;
  expires_at: string;
  can_download: boolean;
  file: { name: string; size: number; preview: Version["preview"]; pages: boolean; created_at: string };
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
  text_languages: string[];
  example: string;
  languages: { code: string; name: string }[];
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
