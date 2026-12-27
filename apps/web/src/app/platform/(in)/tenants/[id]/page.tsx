import type { Metadata } from "next";
import Link from "next/link";
import { ApiForm } from "@/components/api-form";
import { LimitFields } from "@/components/limits";
import { LocalDate } from "@/components/local-date";
import { PlatformEventList } from "@/components/platform-events";
import { TenantSetup } from "@/components/tenant-setup";
import { Back, Empty, Facts, Intro, Next, Notice } from "@/components/ui/text";
import { Section } from "@/components/ui/section";
import { Check, Checkbox, FormField, Hint, Input, Select, Textarea } from "@/components/ui/field";
import { Usage } from "@/components/usage";
import { load } from "@/lib/api";
import { allows, day, share, statuses, type Plan, type PlatformEvents, type Tenant } from "@/lib/platform";
import { size } from "@/lib/storage";
import { Ring } from "@/components/ui/ring";

export const metadata: Metadata = { title: "Organization" };

type Props = { params: Promise<{ id: string }>; searchParams: Promise<{ cursor?: string | string[]; days?: string | string[] }> };

export default async function TenantPage({ params, searchParams }: Props) {
  const [{ id: raw }, { cursor = "", days }] = await Promise.all([params, searchParams]);
  const id = encodeURIComponent(raw);
  const t = await load<Tenant>(`/platform/tenants/${id}`);
  const [{ events, next_cursor }, { plans }] = await Promise.all([
    load<PlatformEvents>(`/platform/events?${new URLSearchParams({ tenant: t.id, cursor: String(cursor), limit: "20" })}`),
    load<{ plans: Plan[] }>("/platform/plans"),
  ]);
  return (
    <>
      <Back href="/platform/tenants">All organizations</Back>
      <h1>{t.name}</h1>
      <Facts>
        <div><dt>State</dt><dd>{statuses[t.status]}</dd></div>
        <div><dt>Address</dt><dd>{t.address}</dd></div>
        <div><dt>Created</dt><dd><LocalDate value={t.created_at} /></dd></div>
        <div><dt>Plan</dt><dd>{t.subscription?.plan_name ?? "None"}</dd></div>
        {t.people !== null && <div><dt>People</dt><dd>{t.people.toLocaleString("en")}{t.most_people !== null && ` of ${t.most_people.toLocaleString("en")}`}</dd></div>}
      </Facts>
      {t.suspension && (
        <section aria-label="Suspension"><Notice tone="bad">
          <p>Suspended since <LocalDate value={t.suspension.since} time />, {t.suspension.by || "at the command line"}.</p>
          {t.suspension.reason && <p>{t.suspension.reason}</p>}
        </Notice></section>
      )}

      <TenantSetup tenant={t} />

      <Section title="Storage" titleId="space">
        {!t.connected || t.quota_gb === null ? (
          <Empty>This organization has no file storage yet.</Empty>
        ) : (
          <>
            <div className="flex items-center gap-5">
              <Ring aria-labelledby="space used" share={share(t)} full={share(t) >= 0.9} />
              <div>
                <p id="used" className="text-2xl font-bold tracking-tight tabular-nums">{size(t.stored)} of {t.quota_gb.toLocaleString("en")} GB</p>
                <Intro>{t.files === 1 ? "1 file" : `${t.files.toLocaleString("en")} files`}.</Intro>
              </div>
            </div>
          </>
        )}
      </Section>
      {t.status !== "provisioning" && <Usage tenant={t.id} wanted={days} path={`/platform/tenants/${t.id}`} />}

      <Agreement tenant={t} plans={plans} />

      <Section title="Limits">
        <Intro className="mb-4">
          {t.subscription && (t.subscription.own_limits ? `These are its own and do not follow the plan ${t.subscription.plan_name}. ` : `They come from the plan ${t.subscription.plan_name}. Other numbers here count only for this organization, and it no longer follows the plan. `)}
          Less than it has already deletes nothing and locks nobody out; it only stops new uploads and invitations.
        </Intro>
        <ApiForm key={`${t.quota_gb} ${t.max_file_mb} ${t.most_people}`} method="PUT" path={`/platform/tenants/${t.id}/limits`} submit="Save limits" done="Saved." keep inline>
          <LimitFields now={t} />
        </ApiForm>
      </Section>

      <Section title="Name">
        <Intro className="mb-4">People of the organization see it when they sign in. The address stays the same.</Intro>
        <ApiForm key={t.name} method="PATCH" path={`/platform/tenants/${t.id}`} submit="Save name" done="Saved." keep inline>
          <FormField>
            Name of the organization
            <Input name="name" data-as="text" required maxLength={200} defaultValue={t.name} />
          </FormField>
        </ApiForm>
      </Section>

      {t.status !== "provisioning" && <Switch tenant={t} />}

      <Section title="What was done">
        {events.length === 0 ? <Empty>Nothing was written down yet.</Empty> : <PlatformEventList events={events} ofOne />}
        {next_cursor && <Next href={`/platform/tenants/${t.id}?${new URLSearchParams({ cursor: next_cursor })}`}>Older entries</Next>}
      </Section>
    </>
  );
}

/** The plan of an organization and for how long it has it. */
function Agreement({ tenant: t, plans }: { tenant: Tenant; plans: Plan[] }) {
  const s = t.subscription;
  const possible = plans.filter((p) => p.offered || p.id === s?.plan_id);
  return (
    <Section title="Plan">
      {possible.length === 0 ? <Empty>There is no plan yet. <Link href="/platform/plans">Add one</Link> to give several organizations the same limits.</Empty> : (
        <>
          <Intro className="mb-4">
            {s ? <>It has the plan {s.plan_name} since <LocalDate value={s.since} />{s.ends_on && <>, until {day(s.ends_on)}</>}. </> : "It has no plan. "}
            Nothing happens by itself after the last day. The overview reminds you 30 days before.
          </Intro>
          <ApiForm key={JSON.stringify(s)} method="PUT" path={`/platform/tenants/${t.id}/subscription`} submit="Save plan" done="Saved." keep>
            <FormField>
              Plan
              <Select name="plan_id" defaultValue={s?.plan_id ?? ""}>
                <option value="">No plan</option>
                {possible.map((p) => <option key={p.id} value={p.id}>{`${p.name}: ${allows(p)}${p.offered ? "" : " (not offered any more)"}`}</option>)}
              </Select>
            </FormField>
            <FormField>
              Last day
              <Input type="date" name="ends_on" data-as="day" min="2000-01-01" max="2999-12-31" defaultValue={s?.ends_on ?? ""} />
              <Hint as="span">Leave it empty if the end is open.</Hint>
            </FormField>
            <FormField>
              Customer number
              <Input name="reference" data-as="text" maxLength={100} defaultValue={s?.reference} autoComplete="off" />
              <Hint as="span">From your system for invoices. It is in the table of the use.</Hint>
            </FormField>
            <Check>
              <Checkbox name="own_limits" defaultChecked={s?.own_limits} />
              Keep its present limits instead of those of the plan
            </Check>
          </ApiForm>
        </>
      )}
    </Section>
  );
}

/** Suspends an organization or lets it in again. */
function Switch({ tenant: t }: { tenant: Tenant }) {
  const suspended = t.status === "suspended";
  return (
    <Section title={suspended ? "Activate" : "Suspend"}>
      <Intro className="mb-4">
        {suspended
          ? "Everybody can sign in again. Emails and workflows that waited go on."
          : "Everybody is signed out at once and cannot sign in, and links for people outside stop working. Emails, workflows and destructions wait. Nothing is deleted, and you can activate the organization at any time."}
      </Intro>
      <ApiForm key={t.status} method="POST" path={`/platform/tenants/${t.id}/${suspended ? "activate" : "suspend"}`} submit={suspended ? "Activate organization" : "Suspend organization"} done={suspended ? "Activated." : "Suspended."}>
        <FormField>
          Reason
          <Textarea name="reason" data-as="text" required rows={2} maxLength={1000} />
          <Hint as="span">Only operators see it.</Hint>
        </FormField>
      </ApiForm>
    </Section>
  );
}
