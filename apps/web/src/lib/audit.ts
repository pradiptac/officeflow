import type { AuditEvent } from "./types";

/** Everything that is written down, as the API groups it, and how it continues after a name: "Asha opened …". */
export const actions = {
  access: { name: "Signing in", actions: {
    "user.login": "signed in",
    "user.logout": "signed out",
    "user.session_ended": "was signed out",
  } },
  people: { name: "People and rights", actions: {
    "user.invited": "invited somebody",
    "user.enabled": "let somebody in again",
    "user.disabled": "locked somebody out",
    "role.created": "created a role",
    "role.changed": "changed a role",
    "role.deleted": "deleted a role",
    "role.granted": "gave a role",
    "role.revoked": "took a role away",
    "group.created": "created a group",
    "group.changed": "renamed a group",
    "group.deleted": "deleted a group",
    "group.member_added": "added somebody to a group",
    "group.member_removed": "removed somebody from a group",
    "department.created": "created a department",
    "department.changed": "changed a department",
    "department.deleted": "deleted a department",
    "department.member_set": "added or changed a member of a department",
    "department.member_removed": "removed somebody from a department",
    "absence.set": "arranged a deputy",
    "absence.ended": "ended an absence",
  } },
  documents: { name: "Documents", actions: {
    "document.registered": "added a document",
    "document.version_added": "added a new version",
    "document.changed": "changed a document",
    "document.moved": "moved a document to another place",
    "document.trashed": "moved a document to the trash",
    "document.restored": "restored a document",
    "document.read": "looked at a document",
    "document.previewed": "opened the file",
    "document.downloaded": "downloaded the file",
    "document.commented": "wrote a comment",
    "document.comment_removed": "removed a comment",
    "folder.created": "created a folder",
    "folder.changed": "changed a folder",
    "folder.deleted": "deleted a folder",
  } },
  sharing: { name: "Sharing", actions: {
    "document.shared": "shared a document",
    "document.unshared": "stopped sharing a document",
    "external_link.created": "created a link for people outside",
    "external_link.revoked": "switched a link off",
    "external_link.opened": "opened a link",
    "external_link.read": "looked at a document through a link",
    "external_link.viewed": "opened the file through a link",
    "external_link.downloaded": "downloaded the file through a link",
  } },
  workflows: { name: "Workflows", actions: {
    "workflow.started": "started a workflow",
    "workflow.step_started": "began a step",
    "workflow.way_chosen": "chose the next way",
    "workflow.waiting": "began to wait",
    "workflow.wait_over": "ended the wait",
    "workflow.step_done": "ended a step",
    "workflow.task_approved": "approved",
    "workflow.task_reviewed": "reviewed",
    "workflow.task_rejected": "rejected",
    "workflow.task_returned": "asked for changes",
    "workflow.task_corrected": "corrected a document",
    "workflow.sent_back": "sent a document back",
    "workflow.overdue": "found an answer overdue",
    "workflow.escalated": "asked other people, because an answer was overdue",
    "workflow.reassigned": "gave a task to somebody else",
    "workflow.person_added": "added somebody to a step",
    "workflow.finished": "ended a workflow",
    "workflow.cancelled": "stopped a workflow",
  } },
  retention: { name: "Archive, retention and legal holds", actions: {
    "document.archived": "archived a document",
    "document.unarchived": "took a document out of the archive",
    "document.retention_set": "chose how long a document is kept",
    "document.hold_placed": "put a document under a legal hold",
    "document.hold_ended": "took a document out of a legal hold",
    "retention.rule_created": "created a retention rule",
    "retention.rule_changed": "changed a retention rule",
    "retention.rule_given": "gave a retention rule to documents",
    "department.retention_set": "chose the retention rule of a department",
    "legal_hold.created": "created a legal hold",
    "legal_hold.released": "released a legal hold",
  } },
  destruction: { name: "Destruction", actions: {
    "destruction.requested": "asked to destroy documents",
    "destruction.approved": "approved the destruction of documents",
    "destruction.rejected": "rejected the destruction of documents",
    "destruction.cancelled": "stopped the destruction of documents",
    "document.destruction_begun": "began to destroy a document",
    "document.destruction_refused": "kept a document, because it may not be destroyed",
    "document.destroyed": "destroyed a document",
    "file.destruction_confirmed": "confirmed that a file is gone",
  } },
  settings: { name: "Templates, tags and settings", actions: {
    "template.created": "created a template",
    "template.changed": "changed a template",
    "template.published": "published a template",
    "template.deleted": "deleted a template",
    "workflow_template.created": "created a kind of workflow",
    "workflow_template.changed": "changed a kind of workflow",
    "workflow_template.published": "published a kind of workflow",
    "workflow_template.deleted": "deleted a kind of workflow",
    "tag.created": "created a tag",
    "tag.changed": "changed a tag",
    "tag.deleted": "deleted a tag",
    "tag.merged": "merged a tag into another one",
    "document_settings.changed": "changed how documents are numbered",
    "external_link_settings.changed": "changed the rules for links",
  } },
  operation: { name: "Files, exports and operation", actions: {
    "audit.exported": "exported the audit log",
    "file.stored": "stored a file",
    "upload.infected": "stopped a file with a virus",
    "upload.unchecked": "stopped a file that could not be checked for viruses",
    "upload.quarantine_ended": "deleted a stopped file",
    "storage.missing": "found that a file is missing",
    "storage.changed": "found that a file was changed from outside",
    "storage.unknown": "found a file that belongs to nothing",
    "files.connected": "connected the storage",
    "files.limits_changed": "changed the limits",
    "files.check_requested": "asked for a check of the storage",
    "files.reread_requested": "asked to read all files again",
    "search.reindex_requested": "asked to build the search again",
    "tenant.created": "created this company",
    "tenant.activated": "switched this company on",
    "tenant.suspended": "switched this company off",
    "tenant.renamed": "gave this company another name",
    "tenant.setup_continued": "went on with setting up this company",
    "tenant.setup_stopped": "stopped setting up this company",
    "tenant.invitation_repeated": "sent the invitation of the first administrator again",
    "tenant.subscription_changed": "changed the plan of this company",
  } },
} as const satisfies Record<string, { name: string; actions: Record<string, string> }>;

const sentences: Record<string, string> = Object.assign({}, ...Object.values(actions).map((g) => g.actions));

const kinds = { visitor: "Somebody outside", operator: "The operator of the platform", system: "The system" } as const;

export const actorName = ({ kind, name }: AuditEvent["actor"]): string => (kind === "user" ? name || "Somebody who is not here any more" : kinds[kind]);
export const others = Object.entries(kinds).map(([id, name]) => ({ id, name }));

/** What happened, after the name of who did it. */
export function sentence({ action, outcome }: Pick<AuditEvent, "action" | "outcome">): string {
  const done = sentences[action] ?? action;
  if (outcome === "success" || action === "document.destruction_refused") { // that is what it says already
    return done;
  }
  return action === "user.login" ? "did not let somebody in" : action === "external_link.opened" ? "could not open a link" : `was refused: ${done}`;
}

/** What it was done to. People, for example, are only named in the details if the action is about their group. */
export function subject({ document_id, resource, can_open }: Pick<AuditEvent, "document_id" | "resource" | "can_open">, names: Record<string, string>): { name: string; href: string | null } | null {
  const id = document_id ?? resource.id;
  if (document_id) {
    return { name: names[id] ?? "A document that is gone", href: can_open ? `/documents/${id}` : null };
  }
  if (resource.type === "destruction_request") {
    return { name: "The request", href: `/retention/destruction/${id}` };
  }
  return names[id] ? { name: names[id], href: null } : null;
}

/** Words for the names of the details that do not say it themselves. */
const labels: Record<string, string> = {
  active: "In use", department_id: "Department", document_ids: "Documents", effect: "Effect", first_day: "First day", for: "Instead of", from: "Before", group_id: "Group", hold_id: "Legal hold",
  deputy_id: "Deputy", last_day: "Last day", manager: "Manages it", owner_id: "Owner", parent_id: "Belongs to", restricted: "Only for some people", retention_policy_id: "Retention rule", to: "After",
  user_id: "Person", workflow_version: "Version of the workflow", way: "Way", author_id: "Written by", allow: "Allowed", deny: "Denied", ip: "Address",
  quota_gb: "Storage in GB", max_file_mb: "Largest file in MB", most_people: "Most people",
};
const hidden = ["document_id", "grant_id", "visit_id", "upload_id", "comment_id"]; // numbers that nobody looks up here
const isID = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/;

export const capital = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);
const word = (key: string) => labels[key] ?? (/^[a-z][a-z_]*$/.test(key) ? capital(key).replaceAll("_", " ").replace(/ ids?$/, "") : key);

function say(value: unknown, names: Record<string, string>): string {
  if (value === null || value === undefined || value === "") {
    return "nothing";
  }
  if (typeof value === "boolean") {
    return value ? "yes" : "no";
  }
  if (typeof value === "string") {
    return names[value] ?? (isID.test(value) ? "something that is gone or that you may not see" : value);
  }
  if (Array.isArray(value)) {
    return value.length === 0 ? "none" : value.map((v) => say(v, names)).join(", ");
  }
  if (typeof value === "object") {
    const entries = Object.entries(value);
    if (entries.length === 2 && "from" in value && "to" in value) {
      return `from ${say(value.from, names)} to ${say(value.to, names)}`;
    }
    return entries.length === 0 ? "none" : entries.map(([k, v]) => `${word(k)}: ${say(v, names)}`).join("; ");
  }
  return String(value);
}

/** The details as pairs of words. What was not set is left out. */
export const facts = (details: Record<string, unknown>, names: Record<string, string>): [string, string][] =>
  Object.entries(details).filter(([key, value]) => value !== null && !hidden.includes(key)).map(([key, value]) => [word(key), say(value, names)]);

export const filters = ["action", "actor", "document", "from", "before", "outcome"] as const;
export type Filters = Partial<Record<(typeof filters)[number], string>>;

/** The filters in an address. Whatever is not one of them is left out. */
export const filtersOf = (params: Record<string, string | string[] | undefined>): Filters =>
  Object.fromEntries(filters.flatMap((f) => (typeof params[f] === "string" && params[f].trim() ? [[f, params[f].trim()]] : [])));

export const auditPath = (filters: Filters, cursor?: string, base = "/audit"): string => {
  const query = new URLSearchParams(Object.entries({ ...filters, cursor }).filter((e): e is [string, string] => Boolean(e[1])));
  return query.size > 0 ? `${base}?${query}` : base;
};

