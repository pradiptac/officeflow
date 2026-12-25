import type { Metadata } from "next";
import Link from "next/link";
import { ApiForm } from "@/components/api-form";
import { Fold } from "@/components/fold";
import { LocalDate } from "@/components/local-date";
import { MarkRead } from "@/components/mark-read";
import { PersonField } from "@/components/person-field";
import styles from "@/components/ui.module.css";
import { CancelWorkflow, GiveTask, InstanceMarks, WorkflowHistory, WorkflowProgress } from "@/components/workflow-progress";
import { load, tryLoad } from "@/lib/api";
import { signedIn } from "@/lib/me";
import type { InstanceDetails, Message, Page, Task } from "@/lib/types";

export const metadata: Metadata = { title: "Workflow" };

export default async function WorkflowPage({ params }: { params: Promise<{ id: string }> }) {
  const [instance] = await Promise.all([load<InstanceDetails>(`/workflow-instances/${encodeURIComponent((await params).id)}`), signedIn()]);
  const { document: about } = instance;
  const messages = await tryLoad<Page<"notifications", Message>>(`/notifications?show=unread&limit=1&document=${about.id}`);
  const active = instance.steps.filter((s) => s.state === "active" && (s.type === "approval" || s.type === "review"));
  const open = (tasks: Task[]) => tasks.filter((t) => t.state === "open" || t.state === "waiting");
  return (
    <>
      {instance.can_open ? <Link href={`/documents/${about.id}`} className={styles.back}>{about.title}</Link> : <Link href="/workflows" className={styles.back}>All workflows</Link>}
      <h1>{instance.name}</h1>
      {messages !== null && messages.notifications.length > 0 && <MarkRead document={about.id} />}
      <p className={styles.intro}>
        For {about.title}, {about.number}, version {instance.document_version}. {instance.started_by.name} started it on <LocalDate value={instance.started_at} />
        {instance.ended_at && <>. It ended on <LocalDate value={instance.ended_at} /></>}.
      </p>
      <div className={styles.status}><InstanceMarks instance={instance} /></div>

      <section className={styles.section}>
        <h2>Progress</h2>
        <WorkflowProgress instance={instance} />
      </section>

      {!instance.ended_at && (instance.can_manage || instance.can_cancel) && (
        <section className={styles.section}>
          <h2>Step in</h2>
          {instance.can_manage && (
            <>
              {instance.needs_help && <p className={`${styles.notice} ${styles.before}`}>Somebody whose answer is needed is missing or can no longer sign in. Add a person, or give their task to somebody else.</p>}
              {[...active.flatMap((s) => open(s.tasks).map((t) => ({ t, title: `Give “${s.name}” of ${t.user.name} to somebody else` }))), ...open(instance.corrections).map((t) => ({ t, title: `Let somebody else correct the document instead of ${t.user.name}` }))].map(({ t, title }) => (
                <Fold key={t.id} title={title}><GiveTask task={t.id} /></Fold>
              ))}
              {active.map((s) => (
                <Fold key={s.id} title={`Add a person to “${s.name}”`}>
                  <ApiForm method="POST" path={`/workflow-instances/${instance.id}/steps/${s.id}/people`} submit="Add" done="Added.">
                    <PersonField />
                  </ApiForm>
                </Fold>
              ))}
            </>
          )}
          {instance.can_cancel && <CancelWorkflow instance={instance} />}
        </section>
      )}

      <section className={styles.section}>
        <h2>History</h2>
        <WorkflowHistory instance={instance} />
      </section>
    </>
  );
}
