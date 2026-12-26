import { Activity, Archive, BookOpenText, Building2, ChartColumn, FileText, Gauge, HardDrive, House, LayoutTemplate, Layers, type LucideIcon, Network, ScrollText, Settings, ShieldCheck, SquareCheckBig, Tags, Users, UsersRound, Workflow } from "lucide-react";

export type Target = { href: string; label: string; icon: keyof typeof icons; needs?: string | string[] };
export type NavGroup = { name?: string; targets: Target[] };

/** By name, because a server component cannot give a function to the browser. */
export const icons = { Activity, Archive, BookOpenText, Building2, ChartColumn, FileText, Gauge, HardDrive, House, LayoutTemplate, Layers, Network, ScrollText, Settings, ShieldCheck, SquareCheckBig, Tags, Users, UsersRound, Workflow } satisfies Record<string, LucideIcon>;

const ofTenant: NavGroup[] = [
  { targets: [
    { href: "/", label: "Start", icon: "House" },
    { href: "/tasks", label: "Tasks", icon: "SquareCheckBig" },
    { href: "/documents", label: "Documents", icon: "FileText" },
  ] },
  { name: "Rules for documents", targets: [
    { href: "/templates", label: "Templates", icon: "LayoutTemplate", needs: "templates.manage" },
    { href: "/workflows", label: "Workflows", icon: "Workflow", needs: "workflows.manage" },
    { href: "/retention", label: "Retention", icon: "Archive", needs: ["retention.manage", "legal_holds.manage", "documents.destroy"] },
    { href: "/tags", label: "Tags", icon: "Tags" },
  ] },
  { name: "Organization", targets: [
    { href: "/people", label: "People", icon: "Users" },
    { href: "/departments", label: "Departments", icon: "Network" },
    { href: "/groups", label: "Groups", icon: "UsersRound" },
    { href: "/roles", label: "Roles", icon: "ShieldCheck", needs: "roles.manage" },
  ] },
  { name: "System", targets: [
    { href: "/audit", label: "Audit log", icon: "ScrollText", needs: "audit.view" },
    { href: "/storage", label: "Storage", icon: "HardDrive", needs: "storage.view" },
    { href: "/settings", label: "Settings", icon: "Settings", needs: "settings.manage" },
  ] },
];

/** Where somebody may go. The API checks every request itself. */
export function tenantNavigation(permissions: string[]): NavGroup[] {
  const may = ({ needs }: Target) => !needs || [needs].flat().some((p) => permissions.includes(p));
  return ofTenant.map((group) => ({ ...group, targets: group.targets.filter(may) })).filter((group) => group.targets.length > 0);
}

export const platformNavigation: NavGroup[] = [
  { targets: [
    { href: "/platform/overview", label: "Overview", icon: "Gauge" },
    { href: "/platform/tenants", label: "Organizations", icon: "Building2" },
    { href: "/platform/plans", label: "Plans", icon: "Layers" },
    { href: "/platform/usage", label: "Usage", icon: "ChartColumn" },
  ] },
  { name: "System", targets: [
    { href: "/platform/health", label: "Health", icon: "Activity" },
    { href: "/platform/log", label: "Log", icon: "BookOpenText" },
  ] },
];
