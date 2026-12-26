import type { Document } from "@/lib/types";
import { LocalDate } from "./local-date";
import { Notice } from "./ui/text";

/** Tells everybody who sees a document that it may soon be gone. */
export function DestructionNotice({ document: { destruction } }: { document: Pick<Document, "destruction"> }) {
  if (!destruction) {
    return null;
  }
  return (
    <Notice>
      {destruction.due_at ? (
        <><strong>This document will be destroyed for good, not before <LocalDate value={destruction.due_at} />.</strong> If it is still needed, tell the people who look after your documents. They can stop it until then.</>
      ) : (
        <>Since <LocalDate value={destruction.requested_at} /> there is a request to destroy this document for good. Nobody has approved it yet.</>
      )}
    </Notice>
  );
}
