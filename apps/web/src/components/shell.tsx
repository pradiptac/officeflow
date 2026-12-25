import type { ReactNode } from "react";
import type { Me } from "@/lib/types";
import { Tabs } from "./tabs";
import styles from "./ui.module.css";

/** The frame around every page of a signed-in user. */
export function Shell({ me, children }: { me: Me; children: ReactNode }) {
  return (
    <div className={styles.shell}>
      <a href="#content" className={styles.skip}>Skip to content</a>
      <header className={styles.bar}>
        <p className={styles.tenant}>{me.tenant.name}</p>
        <form action="/api/v1/auth/logout" method="post" className={styles.account}>
          <span>{me.user.name || me.user.email}</span>
          <button className={styles.quiet}>Sign out</button>
        </form>
      </header>
      <Tabs permissions={me.permissions} />
      <main id="content" tabIndex={-1} className={styles.sheet}>{children}</main>
    </div>
  );
}
