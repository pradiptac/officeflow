import { Check, FileText, PenLine } from "lucide-react";
import type { ReactNode } from "react";
import { cn } from "@/lib/cn";

/** The pages before somebody is signed in. Where they sign in, a pile of documents lies on the right. */
export function Entrance({ about = "Document management", pile, children }: { about?: string; pile?: boolean; children: ReactNode }) {
  return (
    <div className={cn("grid min-h-dvh", pile && "lg:grid-cols-[1fr_1.1fr]")}>
      <main className="flex flex-col px-6 py-6 sm:px-12 sm:py-10">
        <p className="flex items-center gap-2.5 text-sm font-semibold">
          <span aria-hidden className="grid size-9 place-items-center rounded-lg bg-secondary text-secondary-foreground"><FileText className="size-4" /></span>
          <span>Corporate DMS<small className="block text-xs leading-tight font-normal text-muted-foreground">{about}</small></span>
        </p>
        <div className="my-auto w-full max-w-md space-y-6 py-12 lg:mx-auto">{children}</div>
      </main>
      {pile && <Pile />}
    </div>
  );
}

const bar = (width: string) => <span key={width} className={`block h-1.5 rounded-full bg-[#e4e1f7] ${width}`} />;

/** Three papers that fan out once. Only decoration, so nobody reads it out. */
function Pile() {
  const paper = "absolute inset-0 rounded-lg shadow-xl shadow-[#2a1f78]/20 motion-safe:animate-[fan_900ms_cubic-bezier(0.2,0.9,0.25,1)_both]";
  return (
    <div aria-hidden className="relative hidden place-items-center overflow-hidden bg-[light-dark(#dad6fd,#1e1f45)] bg-[radial-gradient(rgb(113_86_239/0.28)_1px,transparent_1px)] bg-size-[22px_22px] lg:grid">
      <div className="relative h-96 w-72">
        <div className={`${paper} translate-x-24 translate-y-6 rotate-12 bg-[#b9b0fa]`} />
        <div className={`${paper} translate-x-10 translate-y-1 rotate-6 bg-[#efedff]`} />
        <div className={`${paper} -translate-x-6 -rotate-3 bg-white p-7 text-slate-800`}>
          <div className="flex items-start justify-between">
            <span className="space-y-2">{["w-28", "w-16"].map(bar)}</span>
            <span className="rounded-sm bg-slate-100 px-1.5 py-0.5 text-[0.6875rem] text-slate-500 tabular-nums">2026-000128</span>
          </div>
          <div className="mt-8 space-y-3">{["w-full", "w-11/12", "w-full", "w-4/5"].map(bar)}</div>
          <div className="mt-6 space-y-3">{["w-10/12", "w-9/12", "w-1/2"].map(bar)}</div>
          <div className="absolute right-7 bottom-16 left-7 flex items-end gap-2 border-b border-slate-300 pb-1.5 text-slate-500"><PenLine className="size-4" /><span className="font-serif text-xl leading-none text-[#5a43cf] italic">N. Berger</span></div>
          <span className="absolute -right-10 bottom-7 flex items-center gap-1.5 rounded-md bg-[#cdf96a] px-3 py-1.5 text-sm font-semibold text-[#181a3d] shadow-lg motion-safe:animate-[stamp_300ms_ease-out_800ms_both]"><Check className="size-4" />Approved</span>
        </div>
      </div>
    </div>
  );
}
