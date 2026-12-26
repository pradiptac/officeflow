import type { Metadata } from "next";
import Link from "next/link";
import { ApiForm } from "@/components/api-form";
import { LocalDate } from "@/components/local-date";
import { PlatformEventList } from "@/components/platform-events";
import { TenantSetup } from "@/components/tenant-setup";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { share, statuses, type PlatformEvents, type Tenant } from "@/lib/platform";
import { size } from "@/lib/storage";

export const metadata: Metadata = { title: "Organization" };

type Props = { params: Promise<{ id: string }>; searchParams: Promise<{ cursor?: string | string[] }> };

export default async function TenantPage({ params, searchParams }: Props) {
  const [{ id: raw }, { cursor = "" }] = await Promise.all([params, searchParams]);
  const id = encodeURIComponent(raw);
  const t = await load<Tenant>(`/platform/tenants/${id}`);
  const { events, next_cursor } = await load<PlatformEvents>(`/platform/events?${new URLSearchParams({ tenant: t.id, cursor: String(cursor), limit: "20" })}`);
  return (
    <>
      <Link href="/platform/tenants" className={styles.back}>All organizations</Link>
      <h1>{t.name}</h1>
      <dl className={styles.facts}>
        <div><dt>State</dt><dd>{statuses[t.status]}</dd></div>
        <div><dt>Address</dt><dd>{t.address}</dd></div>
        <div><dt>Created</dt><dd><LocalDate value={t.created_at} /></dd></div>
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
        {t.quota_gb === null || t.max_file_mb === null ? (
          <p className={styles.empty}>This organization has no file storage yet.</p>
        ) : (
          <>
            <p id="used" className={styles.figure}>{size(t.stored)} of {t.quota_gb.toLocaleString("en")} GB</p>
            <progress className={styles.meter} aria-labelledby="space used" max={1} value={share(t)} data-full={share(t) >= 0.9 || undefined} />
            <p className={`${styles.intro} ${styles.before}`}>{t.files === 1 ? "1 file" : `${t.files.toLocaleString("en")} files`}. Less space than is used deletes nothing; it only stops new uploads.</p>
            <ApiForm key={`${t.quota_gb} ${t.max_file_mb}`} method="PATCH" path={`/platform/tenants/${t.id}`} submit="Save limits" done="Saved." keep inline>
              <label className={styles.field}>
                Storage in GB
                <input type="number" name="quota_gb" data-as="number" required min={0} max={1048576} step={1} defaultValue={t.quota_gb} />
              </label>
              <label className={styles.field}>
                Largest file in MB
                <input type="number" name="max_file_mb" data-as="number" required min={1} max={1024} step={1} defaultValue={t.max_file_mb} />
              </label>
            </ApiForm>
          </>
        )}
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
