import Link from "next/link";
import type { ReactNode } from "react";
import { tryLoad } from "@/lib/api";
import type { Me } from "@/lib/types";
import { SearchBox } from "./search-box";
import { Tabs } from "./tabs";
import styles from "./ui.module.css";

/** The frame around every page of a signed-in user. */
export async function Shell({ me, children }: { me: Me; children: ReactNode }) {
  const unread = (await tryLoad<{ unread: number }>("/notifications/count"))?.unread ?? 0;
  return (
    <div className={styles.shell}>
      <a href="#content" className={styles.skip}>Skip to content</a>
      <header className={styles.bar}>
        <p className={styles.tenant}>{me.tenant.name}</p>
        <SearchBox />
        <form action="/api/v1/auth/logout" method="post" className={styles.account}>
          <Link href="/messages" className={styles.messages}>
            Messages{unread > 0 && <> <span className={styles.count}>{unread > 99 ? "99+" : unread} new</span></>}
          </Link>
          <span>{me.user.name || me.user.email}</span>
          <button className={styles.quiet}>Sign out</button>
        </form>
      </header>
      <Tabs permissions={me.permissions} />
      <main id="content" tabIndex={-1} className={styles.sheet}>{children}</main>
    </div>
  );
}
