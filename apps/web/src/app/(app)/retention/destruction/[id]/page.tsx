import type { Metadata } from "next";
import Link from "next/link";
import { redirect } from "next/navigation";
import { ApiButton, ApiForm } from "@/components/api-form";
import { Fold } from "@/components/fold";
import { LocalDate } from "@/components/local-date";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { fate, progress } from "@/lib/destruction";
import { signedIn } from "@/lib/me";
import { documentCount } from "@/lib/retention";
import { size } from "@/lib/storage";
import type { DestructionItem, DestructionRequest } from "@/lib/types";

export const metadata: Metadata = { title: "Request to destroy documents" };

export default async function Request({ params }: { params: Promise<{ id: string }> }) {
  const [{ may, me }, { id }] = await Promise.all([signedIn(), params]);
  if (!may("documents.destroy")) {
    redirect("/retention");
  }
  const path = `/destruction-requests/${encodeURIComponent(id)}`;
  const request = await load<DestructionRequest>(path);
  const { state, items = [] } = request;
  const gone = items.filter((i) => i.state === "destroyed");
  const rest = items.filter((i) => i.state !== "destroyed");
  const open = state === "open" && request.requested_by.id !== me.user.id;
  const left = rest.filter((i) => i.state === "waiting" && !i.problem).length;
  return (
    <>
      <Link href={`/retention/destruction?show=${state === "open" ? "open" : request.can_cancel ? "planned" : "done"}`} className={styles.back}>Destruction</Link>
      <h1>Destroy {documentCount(request.documents)}</h1>
      <p className={styles.intro}>{progress(request)}.</p>
      <p className={styles.text}>{request.reason}</p>
      <dl className={styles.facts}>
        <div><dt>Asked for</dt><dd><LocalDate value={request.requested_at} />, {request.requested_by.name}</dd></div>
        {request.approved_at && <div><dt>Approved</dt><dd><LocalDate value={request.approved_at} />, {request.approved_by?.name}</dd></div>}
        {request.due_at && !request.ended_at && left > 0 && <div><dt>Not destroyed before</dt><dd><LocalDate value={request.due_at} time /></dd></div>}
        {request.ended_at && <div><dt>{state === "rejected" ? "Rejected" : "Stopped"}</dt><dd><LocalDate value={request.ended_at} />, {request.ended_by?.name}</dd></div>}
        {request.end_reason && <div><dt>Because</dt><dd>{request.end_reason}</dd></div>}
      </dl>

      {rest.length > 0 && (
        <section className={styles.section}>
          <h2>{gone.length > 0 ? "Not destroyed" : "Documents"}</h2>
          <ul className={styles.list}>
            {rest.map((i) => (
              <li key={i.number} className={styles.row}>
                <span className={styles.what}>
                  {i.document_id ? <Link href={`/documents/${i.document_id}`}>{i.title}</Link> : i.title || "A document that you cannot see"}
                  <small>{i.number}{i.kept_until && <>, kept until <LocalDate value={`${i.kept_until}T00:00:00`} /></>}</small>
                </span>
                <span className={styles.aside}>{fate(i, state)}</span>
                <span className={styles.when}>{i.ended_at && <LocalDate value={i.ended_at} />}</span>
              </li>
            ))}
          </ul>
        </section>
      )}

      {gone.length > 0 && (
        <section className={styles.section}>
          <h2>Certificate of destruction</h2>
          <p className={`${styles.intro} ${styles.before}`}>
            These documents were removed with all their versions, page pictures, comments, shares, links and workflows. This certificate and the audit log are what is left. The numbers are never used again.
          </p>
          <ul className={styles.list}>{gone.map((i) => <Certificate key={i.number} item={i} />)}</ul>
        </section>
      )}

      {open && (
        <section className={styles.section}>
          <h2>Decide</h2>
          <p className={`${styles.intro} ${styles.before}`}>
            {left === 0
              ? "Something speaks against destroying each of these documents. Reject the request."
              : request.can_approve
                ? "Look at the documents first. After the approval there are 7 days in which it can still be stopped. Then nobody can bring them back."
                : "You do not have access to all of these documents, so you cannot approve the request."}
          </p>
          {request.can_approve && left > 0 && (
            <div className={`${styles.actions} ${styles.between}`}>
              <ApiButton method="POST" path={`${path}/approve`} label="Approve" about="destruction" question={`Destroy ${documentCount(left)} for good?`} detail="It happens in 7 days. Until then it can be stopped, and a legal hold protects a document at any time. The owners get a message." />
            </div>
          )}
          <Reject path={path} />
        </section>
      )}
      {request.can_cancel && !open && (
        <section className={styles.section}>
          <h2>{state === "open" ? "Withdraw" : "Stop"}</h2>
          <p className={`${styles.intro} ${styles.before}`}>{state === "open" ? "Another person has to approve what you have asked for. You can take the request back." : "All documents that are not destroyed yet stay."}</p>
          <ApiForm method="POST" path={`${path}/cancel`} submit={state === "open" ? "Withdraw request" : "Stop destruction"} done="Done.">
            <Reason label="Why do they stay?" />
          </ApiForm>
        </section>
      )}
    </>
  );
}

const Reject = ({ path }: { path: string }) => (
  <Fold title="Reject the request">
    <ApiForm method="POST" path={`${path}/reject`} submit="Reject request" done="Rejected.">
      <Reason label="Why do they stay?" />
    </ApiForm>
  </Fold>
);

const Reason = ({ label }: { label: string }) => (
  <label className={styles.field}>
    {label}
    <textarea name="reason" data-as="text" required rows={3} maxLength={2000} />
  </label>
);

function Certificate({ item }: { item: DestructionItem }) {
  return (
    <li className={styles.certificate}>
      <h3>{item.title}</h3>
      <dl className={styles.facts}>
        <div><dt>Number</dt><dd>{item.number}</dd></div>
        <div><dt>Added</dt><dd><LocalDate value={item.added_at} /></dd></div>
        <div><dt>Retention rule</dt><dd>{item.rule ?? "None, it was in the trash"}</dd></div>
        {item.kept_until && <div><dt>Kept until</dt><dd><LocalDate value={`${item.kept_until}T00:00:00`} /></dd></div>}
        <div><dt>Destroyed</dt><dd>{item.ended_at && <LocalDate value={item.ended_at} time />}</dd></div>
        <div><dt>Gone from backups</dt><dd>{item.backups_until ? <>After <LocalDate value={`${item.backups_until}T00:00:00`} /></> : "Not known"}</dd></div>
      </dl>
      <ul className={styles.sums} aria-label={`Versions of ${item.title}`}>
        {item.versions?.map((v) => <li key={v.number}>Version {v.number}, {size(v.size)}, SHA-256 <code>{v.sha256}</code></li>)}
      </ul>
    </li>
  );
}
