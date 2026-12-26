import type { Metadata } from "next";
import Link from "next/link";
import { ApiForm } from "@/components/api-form";
import { LimitFields } from "@/components/limits";
import { LocalDate } from "@/components/local-date";
import { PlatformEventList } from "@/components/platform-events";
import { TenantSetup } from "@/components/tenant-setup";
import styles from "@/components/ui.module.css";
import { Usage } from "@/components/usage";
import { load } from "@/lib/api";
import { allows, day, share, statuses, type Plan, type PlatformEvents, type Tenant } from "@/lib/platform";
import { size } from "@/lib/storage";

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
      <Link href="/platform/tenants" className={styles.back}>All organizations</Link>
      <h1>{t.name}</h1>
      <dl className={styles.facts}>
        <div><dt>State</dt><dd>{statuses[t.status]}</dd></div>
        <div><dt>Address</dt><dd>{t.address}</dd></div>
        <div><dt>Created</dt><dd><LocalDate value={t.created_at} /></dd></div>
        <div><dt>Plan</dt><dd>{t.subscription?.plan_name ?? "None"}</dd></div>
        {t.people !== null && <div><dt>People</dt><dd>{t.people.toLocaleString("en")}{t.most_people !== null && ` of ${t.most_people.toLocaleString("en")}`}</dd></div>}
      </dl>
      {t.suspension && (
        <section className={`${styles.section} ${styles.notice}`} aria-label="Suspension">
          <p>Suspended since <LocalDate value={t.suspension.since} time />, {t.suspension.by || "at the command line"}.</p>
          {t.suspension.reason && <p>{t.suspension.reason}</p>}
        </section>
      )}

      <TenantSetup tenant={t} />

      <section className={styles.section} aria-labelledby="space">
        <h2 id="space">Storage</h2>
        {!t.connected || t.quota_gb === null ? (
          <p className={styles.empty}>This organization has no file storage yet.</p>
        ) : (
          <>
            <p id="used" className={styles.figure}>{size(t.stored)} of {t.quota_gb.toLocaleString("en")} GB</p>
            <progress className={styles.meter} aria-labelledby="space used" max={1} value={share(t)} data-full={share(t) >= 0.9 || undefined} />
            <p className={styles.intro}>{t.files === 1 ? "1 file" : `${t.files.toLocaleString("en")} files`}.</p>
          </>
        )}
      </section>
      {t.status !== "provisioning" && <Usage tenant={t.id} wanted={days} path={`/platform/tenants/${t.id}`} />}

      <Agreement tenant={t} plans={plans} />

      <section className={styles.section}>
        <h2>Limits</h2>
        <p className={`${styles.intro} ${styles.before}`}>
          {t.subscription && (t.subscription.own_limits ? `These are its own and do not follow the plan ${t.subscription.plan_name}. ` : `They come from the plan ${t.subscription.plan_name}. Other numbers here count only for this organization, and it no longer follows the plan. `)}
          Less than it has already deletes nothing and locks nobody out; it only stops new uploads and invitations.
        </p>
        <ApiForm key={`${t.quota_gb} ${t.max_file_mb} ${t.most_people}`} method="PUT" path={`/platform/tenants/${t.id}/limits`} submit="Save limits" done="Saved." keep inline>
          <LimitFields now={t} />
        </ApiForm>
      </section>

      <section className={styles.section}>
        <h2>Name</h2>
        <p className={`${styles.intro} ${styles.before}`}>People of the organization see it when they sign in. The address stays the same.</p>
        <ApiForm key={t.name} method="PATCH" path={`/platform/tenants/${t.id}`} submit="Save name" done="Saved." keep inline>
          <label className={styles.field}>
            Name of the organization
            <input name="name" data-as="text" required maxLength={200} defaultValue={t.name} />
          </label>
        </ApiForm>
      </section>

      {t.status !== "provisioning" && <Switch tenant={t} />}

      <section className={styles.section}>
        <h2>What was done</h2>
        {events.length === 0 ? <p className={styles.empty}>Nothing was written down yet.</p> : <PlatformEventList events={events} ofOne />}
        {next_cursor && <Link className={styles.next} href={`/platform/tenants/${t.id}?${new URLSearchParams({ cursor: next_cursor })}`}>Older entries</Link>}
      </section>
    </>
  );
}

/** The plan of an organization and for how long it has it. */
function Agreement({ tenant: t, plans }: { tenant: Tenant; plans: Plan[] }) {
  const s = t.subscription;
  const possible = plans.filter((p) => p.offered || p.id === s?.plan_id);
  return (
    <section className={styles.section}>
      <h2>Plan</h2>
      {possible.length === 0 ? <p className={styles.empty}>There is no plan yet. <Link href="/platform/plans">Add one</Link> to give several organizations the same limits.</p> : (
        <>
          <p className={`${styles.intro} ${styles.before}`}>
            {s ? <>It has the plan {s.plan_name} since <LocalDate value={s.since} />{s.ends_on && <>, until {day(s.ends_on)}</>}. </> : "It has no plan. "}
            Nothing happens by itself after the last day. The overview reminds you 30 days before.
          </p>
          <ApiForm key={JSON.stringify(s)} method="PUT" path={`/platform/tenants/${t.id}/subscription`} submit="Save plan" done="Saved." keep>
            <label className={styles.field}>
              Plan
              <select name="plan_id" defaultValue={s?.plan_id ?? ""}>
                <option value="">No plan</option>
                {possible.map((p) => <option key={p.id} value={p.id}>{`${p.name}: ${allows(p)}${p.offered ? "" : " (not offered any more)"}`}</option>)}
              </select>
            </label>
            <label className={styles.field}>
              Last day
              <input type="date" name="ends_on" data-as="day" min="2000-01-01" max="2999-12-31" defaultValue={s?.ends_on ?? ""} />
              <span className={styles.hint}>Leave it empty if the end is open.</span>
            </label>
            <label className={styles.field}>
              Customer number
              <input name="reference" data-as="text" maxLength={100} defaultValue={s?.reference} autoComplete="off" />
              <span className={styles.hint}>From your system for invoices. It is in the table of the use.</span>
            </label>
            <label className={styles.check}>
              <input type="checkbox" name="own_limits" defaultChecked={s?.own_limits} />
              Keep its present limits instead of those of the plan
            </label>
          </ApiForm>
        </>
      )}
    </section>
  );
}

/** Suspends an organization or lets it in again. */
function Switch({ tenant: t }: { tenant: Tenant }) {
  const suspended = t.status === "suspended";
  return (
    <section className={styles.section}>
      <h2>{suspended ? "Activate" : "Suspend"}</h2>
      <p className={`${styles.intro} ${styles.before}`}>
        {suspended
          ? "Everybody can sign in again. Emails and workflows that waited go on."
          : "Everybody is signed out at once and cannot sign in, and links for people outside stop working. Emails, workflows and destructions wait. Nothing is deleted, and you can activate the organization at any time."}
      </p>
      <ApiForm key={t.status} method="POST" path={`/platform/tenants/${t.id}/${suspended ? "activate" : "suspend"}`} submit={suspended ? "Activate organization" : "Suspend organization"} done={suspended ? "Activated." : "Suspended."}>
        <label className={styles.field}>
          Reason
          <textarea name="reason" data-as="text" required rows={2} maxLength={1000} />
          <span className={styles.hint}>Only operators see it.</span>
        </label>
      </ApiForm>
    </section>
  );
}
