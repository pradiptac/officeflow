import type { Page } from "./types";

/** What the API for operators knows, see services/dms/api/openapi/platform.yaml. */
export type Operator = { id: string; email: string; name: string };

export type Tenant = {
  id: string;
  slug: string;
  name: string;
  status: "provisioning" | "active" | "suspended";
  created_at: string;
  connected: boolean; // it has a file storage
  quota_gb: number | null; // null: nobody has decided yet
  max_file_mb: number | null;
  most_people: number | null; // null: no limit
  files: number;
  stored: number; // bytes
  people: number | null; // the most of the last measured day
  subscription: Subscription | null;
  address: string;
  suspension: { since: string; by: string; reason: string } | null;
  setup: Setup | null; // null: it was set up at the command line
};

export type Limits = { quota_gb: number; max_file_mb: number; most_people: number | null };
export type Plan = Limits & { id: string; name: string; offered: boolean; tenants: number; follow: number };
export type Subscription = { plan_id: string; plan_name: string; own_limits: boolean; since: string; ends_on: string | null; reference: string };

export type UsedDay = { day: string; stored: number; files: number; people: number; tenants: number };
export type UsedMonth = { tenant_id: string; slug: string; name: string; plans: string[]; days: number; stored_average: number; stored_most: number; people_most: number };
export type Notice = { tenant_id: string; tenant_name: string; kind: string; ends_on: string | null };
export type Overview = {
  active: number; suspended: number; provisioning: number; stored: number; quota_gb: number; people: number;
  notices: Notice[]; notices_total: number; problems: number; programs_down: number; backups_late: boolean; warnings: number;
};

export type Step = "login" | "storage" | "administrator" | "invitation";
export type Setup = { todo: Step[]; stopped: boolean; problem: string; attempts: number; next_try_at: string; admin_email: string };

/** Of the last five minutes. */
export type Measures = { requests: number; failed: number; slow: number; refused_links: number; failed_logins: number; disk_used: number };
export type Program = { name: string; instance: string; status: "ok" | "degraded" | "unavailable" | "silent"; services: Record<string, boolean>; seen_at: string | null; measures: Measures };
export type Trouble = { tenant_id: string; tenant_name: string; kind: string; count: number; since: string };
export type Backups = { begun_at: string | null; ended_at: string | null; files: number; bytes: number; late: boolean; noted_at: string | null; note_late: boolean };
export type Logs = { sealed_at: string; checked_at: string | null; copied_at: string | null; changed: boolean; late: boolean };
export type Warning = { kind: string; program: string; facts: { count?: number; requests?: number; percent?: number; services?: string[]; ends_on?: string }; since: string };
export type Queue = { name: string; waiting: number; oldest: string | null };
export type Emails = { people: number; last_at: string | null; watching: boolean };
export type Health = { programs: Program[]; problems: Trouble[]; problems_total: number; backups: Backups; logs: Logs; warnings: Warning[]; queues: Queue[]; emails: Emails };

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
  "tenant.renamed": "renamed an organization",
  "tenant.setup_continued": "went on with setting up an organization",
  "tenant.setup_stopped": "stopped setting up an organization",
  "tenant.invitation_repeated": "sent the invitation of the first administrator again",
  "tenant.subscription_changed": "changed the plan of an organization",
  "user.invited": "invited an administrator",
  "role.granted": "gave somebody the administrator role",
  "files.connected": "connected the file storage",
  "files.limits_changed": "changed the limits",
  "files.check_requested": "asked for a check of the files",
  "files.reread_requested": "asked to read files again",
  "file.destruction_confirmed": "confirmed that a file is destroyed",
  "search.reindex_requested": "asked for a new search index",
  "plan.created": "added a plan",
  "plan.changed": "changed a plan",
  "usage.exported": "exported the use of a month",
  "backup.restored": "restored the platform from a backup",
  "log.accepted": "looked into a log that did not fit to its seals",
  "secrets.changed": "changed passwords or keys of the platform",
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

const changedSecrets: Record<string, string> = {
  passwords: "All passwords between the programs",
  keys: "All keys; the old ones still count for a while",
  finish: "The old keys do not count any more",
  certificates: "All certificates between the programs",
};

/** What else the entry says, in words. IDs help nobody here. */
export function facts({ details: d }: Pick<PlatformEvent, "details">): string[] {
  const changed = (name: string, now: string | null, before: string | null) => (now === null || now === before ? null : before === null ? `${name}: ${now}` : `${name}: ${before} → ${now}`);
  const name = d.name as { from?: unknown; to?: unknown } | undefined;
  const people = (value: unknown) => (typeof value === "number" ? value.toLocaleString("en") : "no limit");
  return [
    typeof d.plan === "string" ? changed("Plan", d.plan || "none", typeof d.old_plan === "string" ? d.old_plan || "none" : null) : null,
    typeof name?.from === "string" && typeof name.to === "string" ? `Name: ${name.from} → ${name.to}` : null,
    d.administrator_corrected === true ? "With another address for the first administrator" : null,
    typeof d.what === "string" ? (changedSecrets[d.what] ?? d.what) : null,
    typeof d.reason === "string" ? `Reason: ${d.reason}` : null,
    changed("Storage", asNumber(d.quota_gb, "GB"), asNumber(d.old_quota_gb, "GB")),
    changed("Largest file", asNumber(d.max_file_mb, "MB"), asNumber(d.old_max_file_mb, "MB")),
    "most_people" in d ? changed("People", people(d.most_people), "old_most_people" in d ? people(d.old_most_people) : null) : null,
    d.own_limits === true ? "With limits of its own" : null,
    typeof d.ends_on === "string" ? `Until ${day(d.ends_on)}` : null,
    typeof d.reference === "string" && d.reference ? `Customer number: ${d.reference}` : null,
    typeof d.offered === "boolean" ? (d.offered ? "Offered again" : "Not offered any more") : null,
    typeof d.month === "string" ? `Month: ${monthName(d.month)}` : null,
    typeof d.endpoint === "string" ? `Address: ${d.endpoint}` : null,
    typeof d.files === "number" ? `Files: ${d.files}` : null,
  ].filter((text) => text !== null);
}

const inWords = (date: string, options: Intl.DateTimeFormatOptions) => new Date(date).toLocaleDateString("en-GB", { ...options, timeZone: "UTC" });

/** A day such as 2027-03-31, which is the same everywhere. */
export const day = (date: string) => inWords(date, { dateStyle: "medium" });
export const monthName = (month: string) => inWords(`${month}-01`, { month: "long", year: "numeric" });

/** This month and those before it, such as 2026-12. */
export const lastMonths = (count: number, now = new Date()) => Array.from({ length: count }, (_, i) => new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - i, 1)).toISOString().slice(0, 7));

/** What a plan allows, in one line. */
export const allows = (l: Limits) => [
  `${l.quota_gb.toLocaleString("en")} GB`, `files up to ${l.max_file_mb.toLocaleString("en")} MB`,
  l.most_people === null ? "any number of people" : l.most_people === 1 ? "1 person" : `up to ${l.most_people.toLocaleString("en")} people`,
].join(", ");

export const noticeKinds: Record<string, string> = {
  storage_full: "The storage is full. Nobody there can upload files.",
  subscription_ended: "The subscription has ended",
  storage_almost_full: "The storage is almost full",
  people_full: "All places for people are taken",
  subscription_ending: "The subscription ends soon",
};

export function notice({ kind, ends_on }: Pick<Notice, "kind" | "ends_on">): string {
  const words = noticeKinds[kind] ?? kind;
  return ends_on ? `${words}: ${day(ends_on)}` : words;
}

/** The share of the space that is used, from 0 to 1. */
export const share = (t: Pick<Tenant, "stored" | "quota_gb">) => (t.quota_gb === null ? 0 : t.stored === 0 ? 0 : Math.min(1, t.stored / (t.quota_gb * 2 ** 30)));

const steps: { key: Step; name: string; what: string }[] = [
  { key: "login", name: "Sign-in page", what: "A place of its own where only its people sign in." },
  { key: "storage", name: "File storage", what: "Its own storage must be running. It is connected and tested with a small file." },
  { key: "administrator", name: "First administrator", what: "The organization opens, with one person in it." },
  { key: "invitation", name: "Invitation", what: "An email with a link to choose a password." },
];

/** How far setting up is. Null: there is nothing to show. */
export function setupSteps(t: Pick<Tenant, "status" | "setup">) {
  if (t.status !== "provisioning" || t.setup === null) {
    return null;
  }
  const { todo, stopped } = t.setup;
  const opened = !todo.includes("administrator");
  const left = steps.filter(({ key }) => (key === "invitation" ? !opened || todo.includes(key) : todo.includes(key)));
  return steps.map((step) => ({ ...step, state: !left.includes(step) ? "done" as const : step === left[0] ? (stopped ? "stopped" as const : "active" as const) : "ahead" as const }));
}

/** What is still going on after an organization was opened. */
export function afterwards(t: Pick<Tenant, "status" | "setup">): string | null {
  if (t.status === "provisioning" || t.setup === null) {
    return null;
  }
  const { todo } = t.setup;
  return todo.includes("invitation") ? "The invitation of the first administrator is on its way." : todo.includes("login") ? "The new name is on its way to the sign-in page." : null;
}

/** Whether the page will change by itself soon. */
export const working = ({ setup }: Pick<Tenant, "setup">) => setup !== null && setup.todo.length > 0 && !setup.stopped;

export const programs: Record<string, { name: string; what: string }> = {
  api: { name: "Website", what: "answers the people of all organizations" },
  worker: { name: "Worker", what: "checks and stores files, sends emails, keeps the time for workflows" },
  provisioner: { name: "Setup", what: "prepares new organizations" },
  platform: { name: "Administration", what: "answers these pages" },
};

export const programStates: Record<Program["status"], string> = { ok: "Works", degraded: "Works in part", unavailable: "Does not work", silent: "No sign of life" };

const services: Record<string, string> = {
  postgres: "database", valkey: "cache", staging: "place for uploads", solr: "search", clamav: "virus scanner", signatures: "new virus signatures", mail: "mail server", reader: "text reader", keycloak: "sign-in service", alerts: "search for problems",
};

/** What a program cannot reach, in words. */
export function unreachable(p: Pick<Program, "services">): string {
  const names = Object.entries(p.services).filter(([, up]) => !up).map(([name]) => services[name] ?? name);
  return names.length === 0 ? "" : `Cannot reach: ${names.join(", ")}`;
}

/** What a program had to do in the last five minutes. */
export function busy({ measures: m }: Pick<Program, "measures">): string {
  if (m.requests === 0) {
    return "";
  }
  const parts = [m.requests === 1 ? "1 request" : `${m.requests.toLocaleString("en")} requests`];
  if (m.failed > 0) {
    parts.push(m.failed === 1 ? "1 error" : `${m.failed.toLocaleString("en")} errors`);
  }
  if (m.slow > 0) {
    parts.push(`${m.slow.toLocaleString("en")} slow`);
  }
  return `${parts.join(", ")} in the last five minutes`;
}

/** What can be wrong with the platform itself. Programs and backups have their own places on the page. */
export const warnings: Record<string, ((w: Warning) => string) | null> = {
  program_silent: null,
  program_degraded: null,
  many_errors: (w) => `${programs[w.program]?.name ?? w.program}: ${number(w.facts.count)} of ${number(w.facts.requests)} requests end with an error`,
  slow: (w) => `${programs[w.program]?.name ?? w.program}: ${number(w.facts.count)} of ${number(w.facts.requests)} requests take longer than two seconds`,
  disk_full: (w) => `The disk is almost full: ${number(w.facts.percent)} % of it is used`,
  backup_late: null,
  list_late: null,
  log_changed: () => "Somebody has changed a log afterwards. What to do now: “When the logs do not fit” in docs/SECURITY.md.",
  log_late: () => "New entries of the logs are not protected against changes at the moment.",
  certificates_ending: (w) => `The connections between the programs end on ${w.facts.ends_on ? day(w.facts.ends_on) : "a day soon"}. Before that somebody must run “scripts/secrets.sh certificates”.`,
  website_certificate_ending: (w) =>
    `The certificate of the website ends on ${w.facts.ends_on ? day(w.facts.ends_on) : "a day soon"}. Then browsers warn everybody. It should have been renewed already: see “HTTPS” in docs/PRODUCTION.md.`,
  failed_logins: (w) => `Many logins fail: ${number(w.facts.count)} in five minutes. Perhaps somebody tries out passwords.`,
  refused_links: (w) => `Many requests with wrong links, passwords or codes: ${number(w.facts.count)} in five minutes. Perhaps somebody tries them out.`,
};

const number = (n = 0) => n.toLocaleString("en");

/** The warnings that need words of their own. */
export const ownWarnings = (all: Warning[]) => all.flatMap((w) => {
  const words = w.kind in warnings ? warnings[w.kind] : () => w.kind;
  return words ? [{ ...w, text: words(w) }] : [];
});

export const queues: Record<string, string> = {
  uploads: "uploads to check and store",
  texts: "files to read for the search",
  pages: "files to draw as pages",
  search: "documents to add to the search",
  emails: "emails to send",
  timers: "steps of workflows whose time has come",
  destruction: "files to destroy",
  setups: "organizations to set up",
  tasks: "tasks that people have in workflows",
  tasks_overdue: "of these tasks are overdue",
};

/** What waits, in a fixed order. */
export const waiting = (all: Queue[]) => Object.keys(queues).flatMap((name) => all.filter((q) => q.name === name && q.waiting > 0)).map((q) => ({ ...q, title: queues[q.name] }));

/** Kinds of problems: one of them, and several of them. */
export const troubles: Record<string, [one: string, several: string]> = {
  upload_waiting: ["1 upload waits to be stored", "# uploads wait to be stored"],
  upload_failed: ["1 upload could not be stored", "# uploads could not be stored"],
  upload_infected: ["1 upload has a virus and is locked away", "# uploads have a virus and are locked away"],
  storage_leftover: ["1 unused file cannot be removed from the storage", "# unused files cannot be removed from the storage"],
  storage_finding: ["1 file in the storage is missing, changed or unknown", "# files in the storage are missing, changed or unknown"],
  check_incomplete: ["The last check of the storage was not complete", "The last check of the storage was not complete"],
  check_late: ["The daily check of the storage is late", "The daily check of the storage is late"],
  read_back_late: ["1 file was not read again for more than 45 days", "# files were not read again for more than 45 days"],
  destruction_unconfirmed: ["1 destroyed file is not confirmed to be gone", "# destroyed files are not confirmed to be gone"],
  destruction_failing: ["1 file could not be destroyed yet", "# files could not be destroyed yet"],
  destruction_late: ["The destruction of 1 document is late", "The destruction of # documents is late"],
  workflow_stuck: ["1 workflow cannot go on by itself", "# workflows cannot go on by themselves"],
  email_waiting: ["1 email waits for the mail server", "# emails wait for the mail server"],
  email_failed: ["1 email could not be sent", "# emails could not be sent"],
  search_refused: ["The search does not accept 1 document", "The search does not accept # documents"],
  search_late: ["1 document waits for the search", "# documents wait for the search"],
  search_check_late: ["The daily check of the search is late", "The daily check of the search is late"],
  text_failed: ["The text of 1 file could not be read", "The text of # files could not be read"],
  text_waiting: ["1 file waits for its text to be read", "# files wait for their text to be read"],
  pages_failed: ["The pages of 1 file could not be drawn", "The pages of # files could not be drawn"],
  pages_waiting: ["1 file waits for its pages to be drawn", "# files wait for their pages to be drawn"],
  setup_waiting: ["Setting up does not go on", "Setting up does not go on"],
};

export function trouble({ kind, count }: Pick<Trouble, "kind" | "count">): string {
  const words = troubles[kind];
  return words ? words[count === 1 ? 0 : 1].replace("#", count.toLocaleString("en")) : kind;
}
