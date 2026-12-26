import { call, understand, unknownProblem, type Answer } from "./form";
import type { Document, Upload } from "./types";

/** What a file shall become: a new document, or a version of an existing one. */
export type Target = { path: string; body: Record<string, unknown> };

export type Progress =
  | { state: "waiting" }
  | { state: "sending"; part: number } // 0 to 1
  | { state: "checking" } // on the server; the browser is no longer needed
  | { state: "done"; document: Pick<Document, "id" | "number"> }
  | { state: "failed"; problem: string; again: boolean };

type Report = (progress: Progress) => void;

/**
 * Sends a file. The server learns first what it shall become, so the person can leave as
 * soon as the content has arrived. Sending again with the same key continues instead of
 * making a second document. Returns the upload, or null after a problem.
 */
export async function sendFile(file: File, key: string, target: Target, report: Report, put: Put = putContent): Promise<string | null> {
  const fail = ({ problem, code }: Answer<unknown>) => {
    // The key of an ended upload is used up.
    report({ state: "failed", problem: problem ?? unknownProblem, again: code === undefined || mayWorkLater.has(code) });
    return null;
  };
  report({ state: "sending", part: 0 });
  const upload = await call<Upload>("POST", "/uploads", { name: file.name, size: file.size }, { "Idempotency-Key": key });
  if (!upload.data) {
    return fail(upload);
  }
  const request = await call("POST", target.path, { ...target.body, upload_id: upload.data.id });
  if (request.problem !== undefined) {
    return fail(request);
  }
  const sent = await put(`/uploads/${upload.data.id}/content`, file, (part) => report({ state: "sending", part }));
  if (sent.problem !== undefined) {
    return fail(sent);
  }
  report({ state: "checking" });
  return upload.data.id;
}

const mayWorkLater = new Set(["INTERNAL_ERROR", "STORAGE_UNAVAILABLE", "UPLOAD_INTERRUPTED", "TOO_MANY_UPLOADS", "TOO_MANY_REQUESTS", "NOT_LOGGED_IN", "IDENTITY_UNAVAILABLE", "QUOTA_EXCEEDED"]);

/** Waits until the server has checked and stored a file. */
export async function follow(id: string, report: Report, stopped: () => boolean, pause = wait): Promise<void> {
  for (let delay = 500; ; delay = Math.min(delay * 1.5, 5000)) {
    await pause(delay);
    if (stopped()) {
      return;
    }
    const { data: upload, code } = await call<Upload>("GET", `/uploads/${id}`);
    if (code === "NOT_LOGGED_IN" || code === "NOT_FOUND") {
      return; // it goes on without us
    }
    if (upload?.document_id) {
      const { data } = await call<Document>("GET", `/documents/${upload.document_id}`);
      if (data) {
        report({ state: "done", document: data });
        return;
      }
    } else if (upload && problemOf(upload)) {
      report({ state: "failed", problem: problemOf(upload)!, again: false });
      return;
    }
  }
}

/** Why an upload did not become a document, or null if it still can. */
export function problemOf({ state, reason }: Pick<Upload, "state" | "reason">): string | null {
  switch (state) {
    case "infected":
      return `Refused: it contains malware (${reason}).`;
    case "failed":
      if (reason === "HAS_PASSWORD") {
        return "Refused: archives with a password cannot be checked for malware. Upload it without the password.";
      }
      return reason === "CANNOT_BE_CHECKED"
        ? "Refused: it cannot be checked for malware, for example because it is packed too often."
        : "It could not be stored. Upload it again.";
    case "expired":
      return "It was not sent completely. Upload it again.";
  }
  return null;
}

const wait = (ms: number) => new Promise<void>((done) => setTimeout(done, ms));

type Put = (path: string, file: File, sent: (part: number) => void) => Promise<Answer<unknown>>;

// fetch() cannot tell how much was sent.
const putContent: Put = (path, file, sent) =>
  new Promise((resolve) => {
    const request = new XMLHttpRequest();
    request.open("PUT", `/api/v1${path}`);
    request.upload.onprogress = (event) => sent(file.size > 0 ? Math.min(event.loaded / file.size, 1) : 1);
    request.onload = () => resolve(understand(request.status, request.responseText));
    request.onerror = () => resolve({ problem: "The connection was interrupted, or the file was changed or removed on your device." });
    request.send(file);
  });
