import type { Metadata } from "next";
import { PlatformEventList } from "@/components/platform-events";
import { Empty, Intro, Next } from "@/components/ui/text";
import { load } from "@/lib/api";
import type { PlatformEvents } from "@/lib/platform";

export const metadata: Metadata = { title: "Log" };

export default async function Log({ searchParams }: { searchParams: Promise<{ cursor?: string | string[] }> }) {
  const { cursor = "" } = await searchParams;
  const { events, next_cursor } = await load<PlatformEvents>(`/platform/events?${new URLSearchParams({ cursor: String(cursor) })}`);
  return (
    <>
      <h1>Log</h1>
      <Intro className="mb-4">What the people who run the platform have done, here and at the command line. Nobody can change it here.</Intro>
      {events.length === 0 ? <Empty>Nothing was written down yet.</Empty> : <PlatformEventList events={events} />}
      {next_cursor && <Next href={`/platform/log?${new URLSearchParams({ cursor: next_cursor })}`}>Older entries</Next>}
    </>
  );
}
