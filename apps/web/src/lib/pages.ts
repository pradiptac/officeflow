import type { FilePages } from "./types";

const reasons: Record<string, string> = {
  HAS_PASSWORD: "The file is protected with a password",
  CANNOT_BE_READ: "The file is damaged",
  TOO_LARGE: "The file is too large",
};

/** What to say about pages that are missing, or nothing. */
export function missingPages({ state, pages, ready, incomplete, problem }: FilePages): string | null {
  if (state === "failed") {
    const reason = reasons[problem];
    const what = ready > 0 ? `the pages after page ${ready}` : "the pages";
    return reason ? `${reason}, so ${what} cannot be shown.` : `At the moment ${what} cannot be shown. Try again in an hour.`;
  }
  if (state === "ready" && incomplete) {
    return pages ? `Only the first ${ready} of ${pages} pages are shown.` : `Only the first ${ready} pages are shown.`;
  }
  return null;
}

/** How long to wait before asking again, in milliseconds: often at first, because most files are quick. */
export const nextLook = (times: number) => Math.min(500 * 1.5 ** times, 5000);
