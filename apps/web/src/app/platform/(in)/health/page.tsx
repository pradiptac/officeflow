import type { Metadata } from "next";
import Link from "next/link";
import { LocalDate } from "@/components/local-date";
import { Hint } from "@/components/ui/field";
import { Empty, Intro } from "@/components/ui/text";
import { Section } from "@/components/ui/section";
import { Item, ItemContent, ItemList, ItemMeta } from "@/components/ui/item";
import { Badge } from "@/components/ui/badge";
import { load } from "@/lib/api";
import { busy, ownWarnings, programs, programStates, trouble, unreachable, waiting, type Emails, type Health, type Program } from "@/lib/platform";
import { size } from "@/lib/storage";

export const metadata: Metadata = { title: "Health" };

export default async function HealthPage() {
  const { programs: running, problems, problems_total, backups, logs, warnings, queues, emails } = await load<Health>("/platform/health");
  const alarming = ownWarnings(warnings);
  const work = waiting(queues);
  const down = running.filter((p) => p.status !== "ok").length;
  return (
    <>
      <h1>Health</h1>
      <Intro>{down === 0 && problems_total === 0 && alarming.length === 0 && !backups.late && !backups.note_late ? "Everything works." : "Something needs your attention."}</Intro>

      {alarming.length > 0 && (
        <Section title="Warnings">
          <ItemList>
            {alarming.map((w) => (
              <Item key={`${w.kind} ${w.program}`}>
                <ItemContent>{w.text}</ItemContent>
                <ItemMeta>Since <LocalDate value={w.since} time /></ItemMeta>
              </Item>
            ))}
          </ItemList>
        </Section>
      )}

      <Section title="Programs">
        <ItemList>
          {running.map((p) => <Row key={`${p.name} ${p.instance}`} program={p} />)}
        </ItemList>
      </Section>

      <Section title="Waiting work">
        <Intro className="mb-4">Of all organizations together, counted once a minute.</Intro>
        {work.length === 0 ? <Empty>Nothing waits.</Empty> : (
          <ItemList>
            {work.map((q) => (
              <Item key={q.name}>
                <ItemContent><strong>{q.waiting.toLocaleString("en")}</strong> {q.title}</ItemContent>
                {q.oldest && <ItemMeta>Since <LocalDate value={q.oldest} time /></ItemMeta>}
              </Item>
            ))}
          </ItemList>
        )}
      </Section>

      <Section title="Emails to operators">
        <ItemList>
          <Told emails={emails} reachable={running.some((p) => p.name === "platform" && p.status !== "silent" && p.services.mail !== false)} />
        </ItemList>
      </Section>

      <Section title="Backups">
        <ItemList>
          <Item>
            <ItemContent>
              <strong>Last backup</strong> everything, at another place
              <small>{backups.begun_at ? <><LocalDate value={backups.begun_at} time />, {backups.files.toLocaleString("en")} files, {size(backups.bytes)}</> : "There has never been one."}</small>
            </ItemContent>
            <Badge tone={backups.late ? "bad" : "good"}>{!backups.begun_at ? "Missing" : backups.late ? "Too old" : "Fresh"}</Badge>
          </Item>
          <Item>
            <ItemContent>
              <strong>List of destroyed documents</strong> so that they do not come back with a backup
              <small>{backups.noted_at ? <>Stored <LocalDate value={backups.noted_at} time /></> : "It was never stored."}</small>
            </ItemContent>
            <Badge tone={backups.note_late ? "bad" : "good"}>{!backups.noted_at ? "Missing" : backups.note_late ? "Too old" : "Fresh"}</Badge>
          </Item>
        </ItemList>
      </Section>

      <Section title="Logs">
        <ItemList>
          <Item>
            <ItemContent>
              <strong>Protection against changes</strong> new entries get a seal every minute, and all seals are checked once a day
              <small>
                Protected until <LocalDate value={logs.sealed_at} time />.{" "}
                {logs.checked_at ? <>All checked <LocalDate value={logs.checked_at} time />.</> : "Not checked yet."}{" "}
                {logs.copied_at ? <>Copied to the place of the backups <LocalDate value={logs.copied_at} time />.</> : "Not copied to another place yet."}
              </small>
            </ItemContent>
            <Badge tone={logs.changed || logs.late ? "bad" : "good"}>{logs.changed ? "Somebody changed a log" : logs.late ? "Too old" : "Unchanged"}</Badge>
          </Item>
        </ItemList>
      </Section>

      <Section title="Problems in organizations">
        <Intro className="mb-4">What the system could not solve by itself. Names of people and documents are left out here; the command “tenantctl problems” tells more.</Intro>
        {problems.length === 0 ? <Empty>There are none.</Empty> : (
          <ItemList>
            {problems.map((p) => (
              <Item key={`${p.tenant_id} ${p.kind}`}>
                <ItemContent>
                  {trouble(p)}
                  <small><Link href={`/platform/tenants/${p.tenant_id}`}>{p.tenant_name}</Link></small>
                </ItemContent>
                <ItemMeta>Since <LocalDate value={p.since} time /></ItemMeta>
              </Item>
            ))}
          </ItemList>
        )}
        {problems_total > problems.length && <Hint className="mt-4">These are the newest {problems.length} of {problems_total.toLocaleString("en")}.</Hint>}
      </Section>
    </>
  );
}

/** Whether operators learn about all this without looking here. */
function Told({ emails: e, reachable }: { emails: Emails; reachable: boolean }) {
  const trouble = e.people === 0 ? "Nobody would get them." : !e.watching ? "Nobody has looked for problems lately." : !reachable ? "The mail server cannot be reached." : "";
  return (
    <Item>
      <ItemContent>
        If something goes wrong, {e.people === 1 ? "1 operator gets" : `${e.people.toLocaleString("en")} operators get`} an email: what is urgent within minutes, everything else once a day.
        <small>{trouble || (e.last_at ? <>Last one <LocalDate value={e.last_at} time /></> : "None was needed yet.")}</small>
      </ItemContent>
      <Badge tone={trouble ? "bad" : "good"}>{trouble ? "Does not work" : "Works"}</Badge>
    </Item>
  );
}

function Row({ program: p }: { program: Program }) {
  const { name, what } = programs[p.name] ?? { name: p.name, what: "" };
  return (
    <Item>
      <ItemContent>
        <strong>{name}</strong> {what}
        {p.status !== "silent" && unreachable(p) && <small>{unreachable(p)}</small>}
        {p.status !== "silent" && busy(p) && <small>{busy(p)}</small>}
        {p.status === "silent" && <small>{p.seen_at ? <>Last seen <LocalDate value={p.seen_at} time /></> : "It has never run."}</small>}
      </ItemContent>
      <Badge tone={p.status === "ok" ? "good" : p.status === "degraded" ? "warn" : "bad"}>{programStates[p.status]}</Badge>
    </Item>
  );
}
