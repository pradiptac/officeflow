import type { Metadata } from "next";
import Link from "next/link";
import { redirect } from "next/navigation";
import { AuditForm } from "@/components/audit-form";
import { LocalDate } from "@/components/local-date";
import styles from "@/components/ui.module.css";
import { Empty, Intro, Next } from "@/components/ui/text";
import { Item, ItemContent, ItemList, ItemMeta } from "@/components/ui/item";
import { Badge } from "@/components/ui/badge";
import { load, tryLoad } from "@/lib/api";
import { actorName, auditPath, facts, filtersOf, others, sentence, subject } from "@/lib/audit";
import { signedIn } from "@/lib/me";
import type { AuditEvent, Page, User } from "@/lib/types";

export const metadata: Metadata = { title: "Audit log" };

export default async function AuditLog({ searchParams }: { searchParams: Promise<Record<string, string | string[] | undefined>> }) {
  const [{ may }, params] = await Promise.all([signedIn(), searchParams]);
  if (!may("audit.view")) {
    redirect("/");
  }
  const filters = filtersOf(params);
  const { actor } = filters;
  const [{ events, names, next_cursor }, person] = await Promise.all([
    load<Page<"events", AuditEvent> & { names: Record<string, string> }>(auditPath(filters, String(params.cursor ?? ""), "/audit-events")),
    actor && !others.some((o) => o.id === actor) ? tryLoad<User>(`/users/${encodeURIComponent(actor)}`) : null,
  ]);
  return (
    <>
      <h1>Audit log</h1>
      <Intro>
        Who did what and when. Nobody can change it here. You only see details that you may know anyway: not those of documents that you cannot open.
      </Intro>
      <AuditForm filters={filters} person={person ? person.name || person.email : undefined}>
        {events.length === 0 ? (
          <Empty>{Object.keys(filters).length > 0 ? "Nothing was written down that fits." : "Nothing was written down yet."}</Empty>
        ) : (
          <ItemList>
            {events.map((e) => <Entry key={e.id} event={e} names={names} />)}
          </ItemList>
        )}
        {next_cursor && <Next href={auditPath(filters, next_cursor)}>Older entries</Next>}
      </AuditForm>
    </>
  );
}

function Entry({ event, names }: { event: AuditEvent; names: Record<string, string> }) {
  const about = event.resource.id === event.actor.id ? null : subject(event, names); // Asha signed in
  const details = event.details ? facts(event.details, names) : null;
  return (
    <Item>
      <ItemContent>
        <strong>{actorName(event.actor)}</strong> {sentence(event)}
        {about && <small>{about.href ? <Link href={about.href}>{about.name}</Link> : about.name}</small>}
      </ItemContent>
      {event.outcome === "denied" && <Badge tone="bad">Refused</Badge>}
      <ItemMeta><LocalDate value={event.occurred_at} time /></ItemMeta>
      {details === null && <small className="basis-full text-[0.8125rem] text-muted-foreground">You may not see the details.</small>}
      {details !== null && details.length > 0 && (
        <details className={styles.more}>
          <summary>Details</summary>
          <dl className={styles.parts}>
            {details.map(([name, value], i) => <div key={i}><dt>{name}</dt><dd>{value}</dd></div>)}
          </dl>
        </details>
      )}
    </Item>
  );
}
