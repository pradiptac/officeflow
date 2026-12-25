import { connection } from "next/server";
import { getSystemStatus, type SystemStatus } from "@/lib/system-status";
import styles from "./page.module.css";

const messages: Record<SystemStatus, { title: string; detail: string }> = {
  ok: { title: "All systems are running", detail: "Every service the DMS needs is available." },
  degraded: { title: "Running with limits", detail: "Documents are available. Some functions, such as search, may not work right now." },
  unavailable: { title: "Temporarily unavailable", detail: "Your documents are safe, but cannot be opened right now. Please try again in a few minutes." },
  unreachable: { title: "No connection to the server", detail: "The website is running, but the server behind it does not answer. Please try again in a few minutes." },
};

export default async function Home() {
  await connection(); // the state is read for each request, never at build time
  const status = await getSystemStatus();
  const { title, detail } = messages[status];
  return (
    <main className={styles.page}>
      <h1 className={styles.product}>Corporate DMS</h1>
      <section className={styles.status} data-status={status} aria-labelledby="status-title">
        <h2 id="status-title" className={styles.title}>{title}</h2>
        <p className={styles.detail}>{detail}</p>
      </section>
    </main>
  );
}
