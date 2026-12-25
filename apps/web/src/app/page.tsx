import { headers } from "next/headers";
import { getSession } from "@/lib/session";
import { getSystemStatus, type SystemStatus } from "@/lib/system-status";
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
  const requested = await headers();
  const [status, session] = await Promise.all([
    getSystemStatus(),
    getSession(requested.get("host") ?? "", requested.get("cookie") ?? ""),
  ]);

  if (session.state === "signed-in") {
    const { user, tenant } = session.me;
    return (
      <main className={styles.page}>
        <header className={styles.bar}>
          <h1 className={styles.product}>{tenant.name}</h1>
          <form action="/api/v1/auth/logout" method="post">
            <button className={styles.secondary}>Sign out</button>
          </form>
        </header>
        {status !== "ok" && <Status status={status} />}
        <section className={styles.section}>
          <h2 className={styles.title}>{user.name ? `Welcome, ${user.name}` : "Welcome"}</h2>
          <p className={styles.detail}>You are signed in as {user.email}.</p>
        </section>
      </main>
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
