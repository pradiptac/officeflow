import type { OutsideLink } from "./types";

/** Why a link does not work, for the people who manage the document. */
export const linkProblems: Record<OutsideLink["problem"], string> = {
  "": "",
  revoked: "Revoked",
  expired: "Expired",
  used_up: "Used up",
  off: "Stopped: links are switched off in your organization",
  creator: "Stopped: the person who made it may not share the document any more",
  trash: "Stopped: the document is in the trash",
  confidential: "Stopped: the document is confidential, and the link has no email addresses",
};

/** What a link gives and who can use it, in a few words. */
export function describeLink(link: OutsideLink): string {
  const who = link.emails.length > 0 ? `code by email to ${link.emails.join(", ")}` : link.password ? "with a password" : "for everyone who has the link";
  const loads = link.max_loads === null ? "" : `, ${link.can_download ? "loaded" : "read"} by ${link.loads} of ${link.max_loads} visitors`;
  return `${link.version === null ? "Always the newest version" : `Version ${link.version}`}${link.can_download ? "" : ", only for reading"}, ${who}${loads}`;
}

/** A day as a date field wants it, some days from now, in the time zone of the reader. */
export function dayFromNow(days: number, now = new Date()): string {
  const day = new Date(now.getFullYear(), now.getMonth(), now.getDate() + days);
  return [String(day.getFullYear()), String(day.getMonth() + 1).padStart(2, "0"), String(day.getDate()).padStart(2, "0")].join("-");
}
