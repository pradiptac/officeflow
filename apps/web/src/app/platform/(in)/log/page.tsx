import type { Metadata } from "next";
import Link from "next/link";
import { PlatformEventList } from "@/components/platform-events";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import type { PlatformEvents } from "@/lib/platform";

export const metadata: Metadata = { title: "Log" };

export default async function Log({ searchParams }: { searchParams: Promise<{ cursor?: string | string[] }> }) {
  const { cursor = "" } = await searchParams;
  const { events, next_cursor } = await load<PlatformEvents>(`/platform/events?${new URLSearchParams({ cursor: String(cursor) })}`);
  return (
    <>
      <h1>Log</h1>
      <p className={`${styles.intro} ${styles.before}`}>What the people who run the platform have done, here and at the command line. Nobody can change it here.</p>
      {events.length === 0 ? <p className={styles.empty}>Nothing was written down yet.</p> : <PlatformEventList events={events} />}
      {next_cursor && <Link className={styles.next} href={`/platform/log?${new URLSearchParams({ cursor: next_cursor })}`}>Older entries</Link>}
    </>
  );
}
