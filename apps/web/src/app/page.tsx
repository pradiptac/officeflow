import { CloudOff, FileText, FileUser, Search, Share2, Upload } from "lucide-react";
import Link from "next/link";
import { DocumentList } from "@/components/document-list";
import { Entrance } from "@/components/entrance";
import { OpenUploads } from "@/components/open-uploads";
import { Shell } from "@/components/shell";
import { SystemNotice } from "@/components/system-notice";
import { TaskList } from "@/components/task-list";
import { Tile } from "@/components/tile";
import { buttonVariants } from "@/components/ui/button";
import { Section } from "@/components/ui/section";
import { Empty, Intro, Next, Notice } from "@/components/ui/text";
import { tryLoad } from "@/lib/api";
import { cn } from "@/lib/cn";
import { listPath, mayUpload } from "@/lib/documents";
import { currentSession } from "@/lib/session";
import { notices } from "@/lib/storage";
import { getSystemStatus, type SystemStatus } from "@/lib/system-status";
import type { Department, Document, Me, MyTask, Page, Storage } from "@/lib/types";

const signInProblems = new Map([
  ["expired", "The sign-in took too long or was interrupted. Please try again."],
  ["no_account", "This account has no access here. Ask your administrator for an invitation."],
  ["unavailable", "Sign-in is not available right now. Please try again in a few minutes."],
]);

type Props = { searchParams: Promise<{ sign_in?: string | string[] }> };

export default async function Home({ searchParams }: Props) {
  const [status, session] = await Promise.all([getSystemStatus(), currentSession()]);

  if (session.state === "signed-in") {
    return <Shell me={session.me}><Start me={session.me} status={status} /></Shell>;
  }

  if (session.state === "signed-out") {
    const { sign_in: reason } = await searchParams;
    const problem = signInProblems.get(String(reason));
    return (
      <Entrance pile>
        {status !== "ok" && <SystemNotice status={status} />}
        <div>
          <h1>Sign in to your documents</h1>
          <Intro className="mt-2 text-base">You continue on the sign-in page of your organization and come back here.</Intro>
        </div>
        {problem && <Notice tone="bad" role="alert">{problem}</Notice>}
        {/* Not a <Link>: the API answers, and it must not be called in advance. */}
        <a className={cn(buttonVariants(), "h-11 w-full text-base sm:w-auto sm:px-8")} href="/api/v1/auth/login">Sign in</a>
      </Entrance>
    );
  }

  // Here only the state helps. "ok" would be wrong if the session could not be read.
  return (
    <Entrance>
      <h1>Corporate DMS</h1>
      <SystemNotice status={session.state === "failed" && status === "ok" ? "unavailable" : status} />
      {session.state === "no-tenant" && (
        <p className="text-sm wrap-anywhere">Is this the address of your organization? It is not in use at the moment. Your administrator can tell you more.</p>
      )}
    </Entrance>
  );
}

function headline(work: Page<"tasks", MyTask> | null) {
  if (work === null) {
    return "Your documents";
  }
  const count = work.tasks.length;
  if (work.next_cursor) {
    return `More than ${count} tasks wait for you`;
  }
  return count === 0 ? "Nothing waits for you" : count === 1 ? "1 task waits for you" : `${count} tasks wait for you`;
}

/** What somebody needs first: their work, the way to their documents, and what is new. */
async function Start({ me, status }: { me: Me; status: SystemStatus }) {
  const may = (permission: string) => me.permissions.includes(permission);
  const [newest, work, places, storage] = await Promise.all([
    tryLoad<Page<"documents", Document>>("/documents?limit=5"),
    tryLoad<Page<"tasks", MyTask>>("/workflow-tasks?limit=5"),
    tryLoad<{ departments: Department[] }>("/departments"),
    may("storage.view") ? tryLoad<Storage>("/storage") : null,
  ]);
  const news = storage ? notices(storage) : [];
  return (
    <>
      {status !== "ok" && <SystemNotice status={status} />}
      <p className="mb-1 text-sm text-muted-foreground">{me.user.name ? `Welcome, ${me.user.name}` : "Welcome"}</p>
      <h1>{headline(work)}</h1>
      <Intro className="mt-2">You are signed in as {me.user.email}.</Intro>
      {news.length > 0 && (
        <section aria-label="Notices">
          <Notice>
            {news.map((text) => <p key={text}>{text}</p>)}
            <Link href="/storage">Open storage</Link>
          </Notice>
        </section>
      )}
      <nav aria-label="Often used" className="mt-6 grid grid-cols-2 gap-3 lg:grid-cols-4">
        {mayUpload(may, places?.departments ?? []) && <Tile href="/documents/upload" icon={<Upload />} title="Upload documents">Several files at once, also large ones</Tile>}
        <Tile href="/search" icon={<Search />} title="Search">Also finds words inside files and scans</Tile>
        <Tile href={listPath({ place: "mine" })} icon={<FileUser />} title="My documents">Those that you own</Tile>
        <Tile href={listPath({ place: "shared" })} icon={<Share2 />} title="Shared with me">What others gave you to read or edit</Tile>
      </nav>
      {work !== null && work.tasks.length > 0 && (
        <Section title="Waiting for you" titleId="waiting">
          <TaskList tasks={work.tasks} />
          <Next href="/tasks" className="mt-0 pt-4">All tasks</Next>
        </Section>
      )}
      <OpenUploads />
      <Section title="Newest documents" titleId="newest">
        {newest === null ? (
          <Empty icon={CloudOff}>They cannot be loaded right now.</Empty>
        ) : newest.documents.length === 0 ? (
          <Empty icon={FileText}>There are no documents yet that you can see.</Empty>
        ) : (
          <DocumentList documents={newest.documents} />
        )}
        <Next href="/documents" className="mt-0 pt-4">All documents</Next>
      </Section>
    </>
  );
}
