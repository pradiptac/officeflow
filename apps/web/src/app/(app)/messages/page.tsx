import type { Metadata } from "next";
import Link from "next/link";
import { ApiButton, ApiForm } from "@/components/api-form";
import { LocalDate } from "@/components/local-date";
import { Empty, Intro, Next, PageHead, Views } from "@/components/ui/text";
import { Item, ItemAside, ItemContent, ItemList, ItemMeta } from "@/components/ui/item";
import { Badge } from "@/components/ui/badge";
import { Section } from "@/components/ui/section";
import { Check, Checkbox } from "@/components/ui/field";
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
      <PageHead>
        <h1>Messages</h1>
        {unread > 0 && !cursor && newest && <ApiButton method="POST" path="/notifications/read" body={{ up_to: newest.id }} label="Mark all as read" about="messages" />}
      </PageHead>
      <Intro>What you are asked to do, what became of your documents, what others wrote about them, and what they have shared with you.</Intro>
      <Views aria-label="Which messages">
        <Link href="/messages" aria-current={show === "all" ? "page" : undefined}>All</Link>
        <Link href="/messages?show=unread" aria-current={show === "unread" ? "page" : undefined}>New</Link>
      </Views>
      {notifications.length === 0 ? (
        <Empty>{show === "unread" ? "Nothing new." : "You have no messages yet."}</Empty>
      ) : (
        <ItemList>
          {notifications.map((m) => {
            const to = place(m);
            return (
              <Item key={m.id}>
                <ItemContent>
                  {to ? <Link href={to}>{subject(m)}</Link> : subject(m)}
                  <small>{news(m)}{m.current && m.kind !== "finished" && m.due_at && <>, due on <LocalDate value={m.due_at} /></>}</small>
                </ItemContent>
                {m.unread && <Badge tone={m.kind === "overdue" || m.kind === "destruction_own" ? "bad" : "info"}>New</Badge>}
                <ItemAside>{m.workflow}<small>{m.document?.number}</small></ItemAside>
                <ItemMeta><LocalDate value={m.created_at} time /></ItemMeta>
              </Item>
            );
          })}
        </ItemList>
      )}
      {next_cursor && <Next href={`/messages?${new URLSearchParams({ show, cursor: next_cursor })}`}>Next page</Next>}

      <Section title="Emails">
        <ApiForm method="PUT" path="/notification-settings" submit="Save" done="Saved." keep>
          <p>Messages always appear on this page. Choose which of them also go to {me.user.email}.</p>
          <Check>
            <Checkbox name="email_tasks" defaultChecked={settings.email_tasks} /> When I have something to do, something is overdue, or a deadline of my documents comes near
          </Check>
          <Check>
            <Checkbox name="email_results" defaultChecked={settings.email_results} /> When a workflow of my documents has ended, or somebody has answered my request
          </Check>
          <Check>
            <Checkbox name="email_comments" defaultChecked={settings.email_comments} /> When others write about my documents, or where I have written too
          </Check>
          <Check>
            <Checkbox name="email_shares" defaultChecked={settings.email_shares} /> When somebody shares documents with me. Those of a few minutes come together
          </Check>
          <p>Emails about comments do not say what was written. For confidential documents, emails contain only the number, not the title.</p>
        </ApiForm>
      </Section>
    </>
  );
}
