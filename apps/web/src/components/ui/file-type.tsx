"use client"; // Otherwise React may send parts of the drawing later, inside a style="…" that our policy for content refuses.

import { cn } from "@/lib/cn";

const kinds: [string, RegExp][] = [
  ["text-orange-700 dark:text-orange-300", /^pdf$/],
  ["text-blue-700 dark:text-blue-300", /^(docx?|odt|rtf)$/],
  ["text-green-700 dark:text-green-300", /^(xlsx?|ods|csv)$/],
  ["text-red-700 dark:text-red-300", /^(pptx?|odp)$/],
  ["text-violet-700 dark:text-violet-300", /^(png|jpe?g|gif|webp|tiff?|bmp|svg|heic)$/],
];

/** A small sheet with the kind of a file on it. The name of the file says the same. */
export function FileType({ name, className }: { name: string; className?: string }) {
  const end = /\.([a-z0-9]{1,4})$/i.exec(name)?.[1]?.toLowerCase() ?? "";
  const colour = kinds.find(([, pattern]) => pattern.test(end))?.[0] ?? "text-slate-600 dark:text-slate-300";
  return (
    <span data-slot="file-type" aria-hidden className={cn("relative grid h-10 w-8 shrink-0", colour, className)}>
      <svg viewBox="0 0 32 40" className="col-start-1 row-start-1 size-full" fill="none">
        <path d="M4.5 1.5h15.2l7.8 7.8v26.2a3 3 0 0 1-3 3h-20a3 3 0 0 1-3-3v-31a3 3 0 0 1 3-3Z" className="fill-current/8 stroke-current/45" strokeWidth="1.25" />
        <path d="M19.5 1.8v5a3 3 0 0 0 3 3h4.8" className="stroke-current/45" strokeWidth="1.25" />
      </svg>
      <span className="col-start-1 row-start-1 mr-0.5 mb-1.5 self-end text-center text-[0.5625rem] leading-none font-semibold tracking-tight">{end.toUpperCase()}</span>
    </span>
  );
}
