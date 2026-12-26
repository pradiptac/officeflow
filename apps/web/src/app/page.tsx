import Link from "next/link";
import { DocumentList } from "@/components/document-list";
import { OpenUploads } from "@/components/open-uploads";
import { Shell } from "@/components/shell";
import { TaskList } from "@/components/task-list";
import ui from "@/components/ui.module.css";
import { tryLoad } from "@/lib/api";
import { currentSession } from "@/lib/session";
import { notices } from "@/lib/storage";
import { getSystemStatus, type SystemStatus } from "@/lib/system-status";
import type { Document, MyTask, Page, Storage } from "@/lib/types";
import styles from "./page.module.css";

const messages: Record<SystemStatus, { title: string; detail: string }> = {
  ok: { title: "All systems are running", detail: "To sign in, open the address of your organization." },
  degraded: { title: "Running with limits", detail: "Documents are available. Some functions, such as search, may not work right now." },
  unavailable: { title: "Temporarily unavailable", detail: "Your documents are safe, but cannot be opened right now. Please try again in a few minutes." },
  unreachable: { title: "No connection to the server", detail: "The website is running, but the server behind it does not answer. Please try again in a few minutes." },
};

const signInProblems = new Map([
  ["expired", "The sign-in took too long or was interrupted. Please try again."],
  ["no_account", "This account has no access here. Ask your administrator for an invitation."],
  ["unavailable", "Sign-in is not available right now. Please try again in a few minutes."],
]);

type Props = { searchParams: Promise<{ sign_in?: string | string[] }> };

export default async function Home({ searchParams }: Props) {
  const [status, session] = await Promise.all([getSystemStatus(), currentSession()]);

  if (session.state === "signed-in") {
    const { me } = session;
    const storage = me.permissions.includes("storage.view") ? await tryLoad<Storage>("/storage") : null;
    const news = storage ? notices(storage) : [];
    const [newest, work] = await Promise.all([
      tryLoad<Page<"documents", Document>>("/documents?limit=5"),
      tryLoad<Page<"tasks", MyTask>>("/workflow-tasks?limit=5"),
    ]);
    return (
      <Shell me={me}>
        {status !== "ok" && <Status status={status} />}
        <h1>{me.user.name ? `Welcome, ${me.user.name}` : "Welcome"}</h1>
        <p className={ui.intro}>You are signed in as {me.user.email}.</p>
        {news.length > 0 && (
          <section className={`${ui.section} ${ui.notice}`} aria-label="Notices">
            {news.map((text) => <p key={text}>{text}</p>)}
            <Link href="/storage">Open storage</Link>
          </section>
        )}
        {work !== null && work.tasks.length > 0 && (
          <section className={ui.section}>
            <h2>Waiting for you</h2>
            <TaskList tasks={work.tasks} />
            <Link className={ui.next} href="/tasks">All tasks</Link>
          </section>
        )}
        <OpenUploads />
        <section className={ui.section}>
          <h2>Newest documents</h2>
          {newest === null ? (
            <p className={ui.empty}>They cannot be loaded right now.</p>
          ) : newest.documents.length === 0 ? (
            <p className={ui.empty}>There are no documents yet that you can see.</p>
          ) : (
            <DocumentList documents={newest.documents} />
          )}
          <Link className={ui.next} href="/documents">All documents</Link>
        </section>
      </Shell>
    );
  }

  if (session.state === "signed-out") {
    const { sign_in: reason } = await searchParams;
    const problem = signInProblems.get(String(reason));
    return (
      <main className={styles.page}>
        <p className={styles.product}>Corporate DMS</p>
        {status !== "ok" && <Status status={status} />}
        <section className={styles.section}>
          <h1 className={styles.title}>Sign in to your documents</h1>
          {problem && <p role="alert" className={styles.problem}>{problem}</p>}
          {/* Not a <Link>: the API answers, and it must not be called in advance. */}
          <a className={styles.primary} href="/api/v1/auth/login">Sign in</a>
        </section>
      </main>
    );
  }

  // Here only the state helps. "ok" would be wrong if the session could not be read.
  return (
    <main className={styles.page}>
      <h1 className={styles.product}>Corporate DMS</h1>
      <Status status={session.state === "failed" && status === "ok" ? "unavailable" : status} />
      {session.state === "no-tenant" && (
        <p className={styles.detail}>Is this the address of your organization? It is not in use at the moment. Your administrator can tell you more.</p>
      )}
    </main>
  );
}

function Status({ status }: { status: SystemStatus }) {
  const { title, detail } = messages[status];
  return (
    <section className={styles.section} data-status={status} aria-labelledby="status-title">
      <h2 id="status-title" className={styles.title}>{title}</h2>
      <p className={styles.detail}>{detail}</p>
    </section>
  );
}
