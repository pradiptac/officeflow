import type { Metadata } from "next";
import { TabRow } from "@/components/tabs";
import styles from "@/components/ui.module.css";
import { operator } from "@/lib/operator";

export const metadata: Metadata = { title: { default: "Platform administration", template: "%s · Platform administration" } };

const tabs = [
  { href: "/platform/overview", label: "Overview" },
  { href: "/platform/tenants", label: "Organizations" },
  { href: "/platform/plans", label: "Plans" },
  { href: "/platform/usage", label: "Usage" },
  { href: "/platform/health", label: "Health" },
  { href: "/platform/log", label: "Log" },
];

/** The frame around every page for operators. */
export default async function PlatformLayout({ children }: { children: React.ReactNode }) {
  const me = await operator();
  return (
    <div className={styles.shell}>
      <a href="#content" className={styles.skip}>Skip to content</a>
      <header className={styles.bar}>
        <p className={styles.tenant}>Platform administration</p>
        <form action="/api/v1/auth/logout" method="post" className={styles.account}>
          <span>{me.name || me.email}</span>
          <button className={styles.quiet}>Sign out</button>
        </form>
      </header>
      <TabRow tabs={tabs} />
      <main id="content" tabIndex={-1} className={styles.sheet}>{children}</main>
    </div>
  );
}
