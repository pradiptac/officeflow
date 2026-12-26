import type { Metadata } from "next";
import { ApiForm } from "@/components/api-form";
import { Fold } from "@/components/ui/fold";
import { LocalDate } from "@/components/local-date";
import { MarkRead } from "@/components/mark-read";
import { PersonField } from "@/components/person-field";
import { Back, Intro, Notice } from "@/components/ui/text";
import { Section } from "@/components/ui/section";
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
      {instance.can_open ? <Back href={`/documents/${about.id}`}>{about.title}</Back> : <Back href="/workflows">All workflows</Back>}
      <h1>{instance.name}</h1>
      {messages !== null && messages.notifications.length > 0 && <MarkRead document={about.id} />}
      <Intro>
        For {about.title}, {about.number}, version {instance.document_version}. {instance.started_by.name} started it on <LocalDate value={instance.started_at} />
        {instance.ended_at && <>. It ended on <LocalDate value={instance.ended_at} /></>}.
      </Intro>
      <div className="mt-3 flex flex-wrap items-center gap-2"><InstanceMarks instance={instance} /></div>

      <Section title="Progress">
        <WorkflowProgress instance={instance} />
      </Section>

      {!instance.ended_at && (instance.can_manage || instance.can_cancel) && (
        <Section title="Step in">
          {instance.can_manage && (
            <>
              {instance.needs_help && <Notice className="mb-4">Somebody whose answer is needed is missing or can no longer sign in. Add a person, or give their task to somebody else.</Notice>}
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
        </Section>
      )}

      <Section title="History">
        <WorkflowHistory instance={instance} />
      </Section>
    </>
  );
}
