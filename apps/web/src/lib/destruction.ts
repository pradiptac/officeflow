import type { DestructionItem, DestructionRequest, Document } from "./types";

const reasons: Record<Exclude<DestructionItem["problem"], "">, string> = {
  LEGAL_HOLD: "it is under a legal hold",
  IN_WORKFLOW: "it is in a workflow",
  VERSION_PENDING: "a new version is on its way",
  NOT_IN_TRASH: "it is not in the trash and has no retention rule",
  NOT_LONG_IN_TRASH: "it was not in the trash for 30 days",
  PERIOD_RUNNING: "its retention period is not over",
  REJECTED: "the request was rejected",
  CANCELLED: "the destruction was stopped",
};

/** What happens or has happened to one document of a request. */
export function fate({ state, problem }: Pick<DestructionItem, "state" | "problem">, request: DestructionRequest["state"]): string {
  switch (state) {
    case "destroyed":
      return "Destroyed";
    case "destroying":
      return "Is being destroyed";
    case "kept":
      return `Kept${problem && `, because ${reasons[problem]}`}`;
    default:
      return problem ? `Would be kept, because ${reasons[problem]}` : request === "open" ? "Waits for approval" : "Will be destroyed";
  }
}

/** What became of a request so far. */
export function progress({ state, documents, destroyed, kept }: Pick<DestructionRequest, "state" | "documents" | "destroyed" | "kept">): string {
  if (state !== "approved") {
    return { open: "Waits for approval", rejected: "Rejected", cancelled: destroyed > 0 ? `Stopped, ${destroyed} destroyed before` : "Stopped" }[state];
  }
  if (destroyed === 0) {
    return kept === documents ? "Everything was kept" : "Approved";
  }
  return destroyed === documents ? "Destroyed" : `${destroyed} of ${documents} destroyed${kept > 0 ? `, ${kept} kept` : ""}`;
}

/** Since when a document can be destroyed. */
export const since = ({ deleted_at, retention }: Pick<Document, "deleted_at" | "retention">): { text: string; day: string | null } =>
  retention?.ends_on ? { text: "Kept until", day: `${retention.ends_on}T00:00:00` } : { text: "In the trash since", day: deleted_at };
