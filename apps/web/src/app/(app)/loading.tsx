/** The outline of a page while it is being loaded. */
export default function Loading() {
  return (
    <div role="status" className="space-y-4 motion-safe:animate-pulse">
      <span className="sr-only">Loading…</span>
      <div className="h-7 w-52 rounded-md bg-muted" />
      <div className="h-4 w-80 max-w-full rounded-md bg-muted" />
      <div className="h-72 rounded-xl border bg-muted/60" />
    </div>
  );
}
