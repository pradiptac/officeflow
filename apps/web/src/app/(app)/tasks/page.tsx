import type { Metadata } from "next";
import Link from "next/link";
import { AbsenceForm } from "@/components/absence";
import { LocalDate } from "@/components/local-date";
import { TaskList } from "@/components/task-list";
import { Empty, Intro, Next, Outcome, Views } from "@/components/ui/text";
import { Item, ItemAside, ItemContent, ItemList, ItemMeta } from "@/components/ui/item";
import { Section } from "@/components/ui/section";
import { load, tryLoad } from "@/lib/api";
import { signedIn } from "@/lib/me";
import type { Absence, MyTask, Page } from "@/lib/types";
import { answers } from "@/lib/workflow";

export const metadata: Metadata = { title: "Tasks" };

const thanks = new Map([
  ["approve", "You have approved it."],
  ["review", "Your review is saved."],
  ["return", "You have sent it back."],
  ["reject", "You have rejected it."],
  ["given", "Somebody else has the task now."],
]);

type Props = { searchParams: Promise<Partial<Record<"show" | "answer" | "cursor", string | string[]>>> };

export default async function Tasks({ searchParams }: Props) {
  const params = await searchParams;
  const done = params.show === "done";
  const query = new URLSearchParams({ show: done ? "done" : "open", cursor: String(params.cursor ?? "") });
  const { me, may } = await signedIn();
  const [{ tasks, next_cursor }, { absence }, looksAfter] = await Promise.all([
    load<Page<"tasks", MyTask>>(`/workflow-tasks?${query}`),
    load<{ absence: Absence | null }>(`/users/${me.user.id}/absence`),
    may("workflows.manage") ? null : tryLoad("/workflow-instances?limit=1"), // maybe those of one department
  ]);
  const answered = thanks.get(String(params.answer));
  const more = next_cursor && <Next href={`/tasks?${new URLSearchParams({ show: done ? "done" : "open", cursor: next_cursor })}`}>Next page</Next>;
  return (
    <>
      <h1>Tasks</h1>
      <Intro>Documents that you should approve, review or correct.</Intro>
      {answered && <Outcome ok role="status" className="mt-3">{answered}</Outcome>}
      <Views aria-label="Which tasks">
        <Link href="/tasks" aria-current={done ? undefined : "page"}>Open</Link>
        <Link href="/tasks?show=done" aria-current={done ? "page" : undefined}>Done by me</Link>
      </Views>
      {tasks.length === 0 ? (
        <Empty>{done ? "You have not answered any task yet, or you can no longer see the documents." : "Nothing waits for you."}</Empty>
      ) : done ? (
        <ItemList>
          {tasks.map((t) => (
            <Item key={t.id}>
              <ItemContent>
                <Link href={`/workflows/${t.instance_id}`}>{t.document.title}</Link>
                <small>{t.step || "Corrections"}, {t.workflow}</small>
              </ItemContent>
              {t.state !== "closed" && <ItemAside>{`You ${answers[t.state].replace(/^has/, "have")}`}</ItemAside>}
              {t.ended_at && <ItemMeta><LocalDate value={t.ended_at} /></ItemMeta>}
            </Item>
          ))}
        </ItemList>
      ) : (
        <TaskList tasks={tasks} />
      )}
      {more}
      {looksAfter !== null && <p className="mt-3"><Link href="/workflows">Workflows that you look after</Link></p>}

      <Section title="When you are away">
        <AbsenceForm user={me.user.id} absence={absence} />
      </Section>
    </>
  );
}
