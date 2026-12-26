import type { Page } from "./types";

/** What the API for operators knows, see services/dms/api/openapi/platform.yaml. */
export type Operator = { id: string; email: string; name: string };

export type Tenant = {
  id: string;
  slug: string;
  name: string;
  status: "provisioning" | "active" | "suspended";
  created_at: string;
  quota_gb: number | null; // null: no file storage yet
  max_file_mb: number | null;
  files: number;
  stored: number; // bytes
  address: string;
  suspension: { since: string; by: string; reason: string } | null;
};

export type PlatformEvent = {
  id: string;
  occurred_at: string;
  actor_kind: "operator" | "command" | "system";
  actor_name: string;
  action: string;
  tenant_id: string | null;
  tenant_name: string;
  about: string;
  outcome: "success" | "denied";
  details: Record<string, unknown>;
};

export type Tenants = Page<"tenants", Tenant>;
export type PlatformEvents = Page<"events", PlatformEvent>;

export const statuses: Record<Tenant["status"], string> = { active: "Active", suspended: "Suspended", provisioning: "Being set up" };

/** How an entry continues after a name: "Olga suspended an organization". */
export const actions: Record<string, string> = {
  "operator.login": "signed in",
  "operator.logout": "signed out",
  "operator.session_ended": "ended a session",
  "operator.added": "added an operator",
  "operator.reset": "reset the login of an operator",
  "operator.removed": "removed an operator",
  "tenant.created": "created an organization",
  "tenant.activated": "activated an organization",
  "tenant.suspended": "suspended an organization",
  "user.invited": "invited an administrator",
  "role.granted": "gave somebody the administrator role",
  "files.connected": "connected the file storage",
  "files.limits_changed": "changed the storage limits",
  "files.check_requested": "asked for a check of the files",
  "files.reread_requested": "asked to read files again",
  "file.destruction_confirmed": "confirmed that a file is destroyed",
  "search.reindex_requested": "asked for a new search index",
};

export function actor(e: Pick<PlatformEvent, "actor_kind" | "actor_name">): string {
  return e.actor_kind === "operator" ? e.actor_name || "An operator" : e.actor_kind === "command" ? "Somebody at the command line" : "The system";
}

export function sentence(e: Pick<PlatformEvent, "action" | "outcome">): string {
  if (e.outcome === "denied" && e.action === "operator.login") {
    return "refused a sign-in: the account is not an operator";
  }
  return actions[e.action] ?? e.action;
}

const asNumber = (value: unknown, unit: string) => (typeof value === "number" ? `${value.toLocaleString("en")} ${unit}` : null);

/** What else the entry says, in words. IDs help nobody here. */
export function facts({ details: d }: Pick<PlatformEvent, "details">): string[] {
  const changed = (name: string, now: string | null, before: string | null) => (now === null || now === before ? null : before === null ? `${name}: ${now}` : `${name}: ${before} → ${now}`);
  return [
    typeof d.reason === "string" ? `Reason: ${d.reason}` : null,
    changed("Storage", asNumber(d.quota_gb, "GB"), asNumber(d.old_quota_gb, "GB")),
    changed("Largest file", asNumber(d.max_file_mb, "MB"), asNumber(d.old_max_file_mb, "MB")),
    typeof d.endpoint === "string" ? `Address: ${d.endpoint}` : null,
    typeof d.files === "number" ? `Files: ${d.files}` : null,
  ].filter((text) => text !== null);
}

/** The share of the space that is used, from 0 to 1. */
export const share = (t: Pick<Tenant, "stored" | "quota_gb">) => (t.quota_gb === null ? 0 : t.stored === 0 ? 0 : Math.min(1, t.stored / (t.quota_gb * 2 ** 30)));
