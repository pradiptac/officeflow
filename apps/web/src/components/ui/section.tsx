import type { ReactNode } from "react";
import { cn } from "@/lib/cn";

type Props = Omit<React.ComponentProps<"section">, "title"> & { title?: ReactNode; titleId?: string };

/** A part of a page: a card with its name on top. In it, a sentence about nothing being there needs no picture. */
export function Section({ className, title, titleId, children, ...props }: Props) {
  return (
    <section data-slot="section" aria-labelledby={titleId} className={cn("mt-5 scroll-mt-28 rounded-xl bg-card shadow-xs", className)} {...props}>
      {title && <h2 id={titleId} className="px-4 pt-4 text-[0.9375rem] sm:px-5 [&+[data-slot=panel]]:pt-3 [&+[data-slot=panel]>[data-slot=item-list]:first-child]:mt-0">{title}</h2>}
      <Panel>{children}</Panel>
    </section>
  );
}

/** What is in the card. */
export function Panel({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="panel"
      className={cn("p-(--panel) [--panel:1rem] sm:[--panel:1.25rem]", className)}
      {...props}
    />
  );
}
