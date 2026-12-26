import type { SystemStatus } from "@/lib/system-status";
import { Notice } from "./ui/text";

const messages: Record<SystemStatus, { title: string; detail: string; tone: "good" | "warn" | "bad" }> = {
  ok: { tone: "good", title: "All systems are running", detail: "To sign in, open the address of your organization." },
  degraded: { tone: "warn", title: "Running with limits", detail: "Documents are available. Some functions, such as search, may not work right now." },
  unavailable: { tone: "bad", title: "Temporarily unavailable", detail: "Your documents are safe, but cannot be opened right now. Please try again in a few minutes." },
  unreachable: { tone: "bad", title: "No connection to the server", detail: "The website is running, but the server behind it does not answer. Please try again in a few minutes." },
};

/** Whether the whole system works. */
export function SystemNotice({ status }: { status: SystemStatus }) {
  const { title, detail, tone } = messages[status];
  return (
    <section data-status={status} aria-labelledby="status-title">
      <Notice tone={tone} className="mt-0 mb-6">
        <h2 id="status-title" className="font-semibold">{title}</h2>
        <p className="text-muted-foreground">{detail}</p>
      </Notice>
    </section>
  );
}
