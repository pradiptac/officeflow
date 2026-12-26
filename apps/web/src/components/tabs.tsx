"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useEffect, useRef } from "react";
import styles from "./ui.module.css";

const tabs: { href: string; label: string; needs?: string | string[] }[] = [
  { href: "/", label: "Start" },
  { href: "/tasks", label: "Tasks" },
  { href: "/documents", label: "Documents" },
  { href: "/templates", label: "Templates", needs: "templates.manage" },
  { href: "/workflows", label: "Workflows", needs: "workflows.manage" },
  { href: "/retention", label: "Retention", needs: ["retention.manage", "legal_holds.manage", "documents.destroy"] },
  { href: "/tags", label: "Tags" },
  { href: "/people", label: "People" },
  { href: "/departments", label: "Departments" },
  { href: "/groups", label: "Groups" },
  { href: "/roles", label: "Roles", needs: "roles.manage" },
  { href: "/audit", label: "Audit log", needs: "audit.view" },
  { href: "/storage", label: "Storage", needs: "storage.view" },
  { href: "/settings", label: "Settings", needs: "settings.manage" },
];

/** The tabs that somebody may open. The API checks every request itself. */
export function Tabs({ permissions }: { permissions: string[] }) {
  return <TabRow tabs={tabs.filter((tab) => !tab.needs || [tab.needs].flat().some((p) => permissions.includes(p)))} />;
}

/** The register: the open tab belongs to the sheet below it. */
export function TabRow({ tabs }: { tabs: { href: string; label: string }[] }) {
  const path = usePathname();
  const nav = useRef<HTMLElement>(null);

  // On a narrow screen the open tab may be outside the visible part.
  useEffect(() => {
    nav.current?.querySelector("[aria-current]")?.scrollIntoView({ block: "nearest", inline: "center" });
  }, [path]);

  return (
    <nav ref={nav} aria-label="Main" className={styles.tabs}>
      {tabs.map((tab) => {
        const open = path === tab.href || (tab.href !== "/" && path.startsWith(`${tab.href}/`));
        return <Link key={tab.href} href={tab.href} className={styles.tab} aria-current={open ? "page" : undefined}>{tab.label}</Link>;
      })}
    </nav>
  );
}
