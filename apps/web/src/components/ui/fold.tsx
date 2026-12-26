import { ChevronRight } from "lucide-react";
import type { ReactNode } from "react";

/** Something that is only shown when somebody wants it. */
export function Fold({ title, open, children }: { title: ReactNode; open?: boolean; children: ReactNode }) {
  return (
    <details data-slot="fold" className="group/fold border-t first:border-t-0 last:-mb-2 [:not(details)+&]:mt-4 [&:first-child>summary]:-mt-2" open={open}>
      <summary className="flex items-center gap-2 rounded-md py-3 text-sm font-medium hover:text-primary">
        <ChevronRight aria-hidden className="size-4 text-muted-foreground transition-transform group-open/fold:rotate-90" />
        {title}
      </summary>
      <div className="pt-1 pb-5 text-sm sm:pl-6">{children}</div>
    </details>
  );
}
