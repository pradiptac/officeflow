import type { Metadata } from "next";
import Link from "next/link";
import { ApiButton, ApiForm } from "@/components/api-form";
import { LocalDate } from "@/components/local-date";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import { news, place, subject } from "@/lib/messages";
import type { Message, NotificationSettings, Page } from "@/lib/types";

export const metadata: Metadata = { title: "Messages" };

type Props = { searchParams: Promise<Partial<Record<"show" | "cursor", string | string[]>>> };

export default async function Messages({ searchParams }: Props) {
  const params = await searchParams;
  const show = params.show === "unread" ? "unread" : "all";
  const cursor = String(params.cursor ?? "");
  const { me } = await signedIn();
  const [{ notifications, next_cursor }, { unread }, settings] = await Promise.all([
    load<Page<"notifications", Message>>(`/notifications?${new URLSearchParams({ show, cursor })}`),
    load<{ unread: number }>("/notifications/count"),
    load<NotificationSettings>("/notification-settings"),
  ]);
  const newest = notifications[0];
  return (
    <>
      <div className={styles.head}>
        <h1>Messages</h1>
        {unread > 0 && !cursor && newest && <ApiButton method="POST" path="/notifications/read" body={{ up_to: newest.id }} label="Mark all as read" about="messages" />}
      </div>
      <p className={styles.intro}>What you are asked to do, what became of your documents, and what others wrote about them.</p>
      <nav aria-label="Which messages" className={styles.views}>
        <Link href="/messages" aria-current={show === "all" ? "page" : undefined}>All</Link>
        <Link href="/messages?show=unread" aria-current={show === "unread" ? "page" : undefined}>New</Link>
      </nav>
      {notifications.length === 0 ? (
        <p className={styles.empty}>{show === "unread" ? "Nothing new." : "You have no messages yet."}</p>
      ) : (
        <ul className={styles.list}>
          {notifications.map((m) => {
            const to = place(m);
            return (
              <li key={m.id} className={styles.row}>
                <span className={styles.what}>
                  {to ? <Link href={to}>{subject(m)}</Link> : subject(m)}
                  <small>{news(m)}{m.current && m.kind !== "finished" && m.due_at && <>, due on <LocalDate value={m.due_at} /></>}</small>
                </span>
                {m.unread && <span className={styles.mark} data-tone={m.kind === "overdue" || m.kind === "destruction_own" ? "bad" : undefined}>New</span>}
                <span className={styles.aside}>{m.workflow}<small>{m.document?.number}</small></span>
                <span className={styles.when}><LocalDate value={m.created_at} time /></span>
              </li>
            );
          })}
        </ul>
      )}
      {next_cursor && <Link className={styles.next} href={`/messages?${new URLSearchParams({ show, cursor: next_cursor })}`}>Next page</Link>}

      <section className={styles.section}>
        <h2>Emails</h2>
        <ApiForm method="PUT" path="/notification-settings" submit="Save" done="Saved." keep>
          <p>Messages always appear on this page. Choose which of them also go to {me.user.email}.</p>
          <label className={styles.check}>
            <input type="checkbox" name="email_tasks" defaultChecked={settings.email_tasks} /> When I have something to do, something is overdue, or a deadline of my documents comes near
          </label>
          <label className={styles.check}>
            <input type="checkbox" name="email_results" defaultChecked={settings.email_results} /> When a workflow of my documents has ended, or somebody has answered my request
          </label>
          <label className={styles.check}>
            <input type="checkbox" name="email_comments" defaultChecked={settings.email_comments} /> When others write about my documents, or where I have written too
          </label>
          <p>Emails about comments do not say what was written. For confidential documents, emails contain only the number, not the title.</p>
        </ApiForm>
      </section>
    </>
  );
}
