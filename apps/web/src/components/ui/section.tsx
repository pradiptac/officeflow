import type { ReactNode } from "react";
import { cn } from "@/lib/cn";

type Props = Omit<React.ComponentProps<"section">, "title"> & { title?: ReactNode; titleId?: string };

/** A part of a page: a frame with its name, and a sheet in it. In it, a sentence about nothing being there needs no picture. */
export function Section({ className, title, titleId, children, ...props }: Props) {
  return (
    <section data-slot="section" aria-labelledby={titleId} className={cn("mt-6 scroll-mt-28 rounded-xl border bg-muted p-[3px]", className)} {...props}>
      {title && <h2 id={titleId} className="px-[calc(1rem-3px)] py-2 text-sm sm:px-[calc(1.25rem-3px)]">{title}</h2>}
      <Panel>{children}</Panel>
    </section>
  );
}

/** The sheet in a frame. */
export function Panel({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="panel"
      className={cn("rounded-[calc(var(--radius-xl)-4px)] border bg-card p-(--panel) shadow-xs [--panel:1rem] sm:[--panel:1.25rem]", className)}
      {...props}
    />
  );
}
