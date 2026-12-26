import { ArrowLeft, CircleAlert, CircleCheck, Inbox, Info, type LucideIcon, TriangleAlert } from "lucide-react";
import Link from "next/link";
import type { ReactNode } from "react";
import { cn } from "@/lib/cn";
import type { Tone } from "./badge";

/** The name of a page and what can be done there. */
export function PageHead({ className, ...props }: React.ComponentProps<"div">) {
  return <div data-slot="page-head" className={cn("flex flex-wrap items-start justify-between gap-x-6 gap-y-3 [&>h1]:min-w-0 [&>h1]:flex-[1_1_16rem]", className)} {...props} />;
}

/** What a page or a part of it is for. */
export function Intro({ className, ...props }: React.ComponentProps<"p">) {
  return <p data-slot="intro" className={cn("mt-1 max-w-2xl text-sm text-muted-foreground", className)} {...props} />;
}

/** One step up. */
export function Back({ className, children, ...props }: React.ComponentProps<typeof Link>) {
  return (
    <Link data-slot="back" className={cn("mb-3 inline-flex items-center gap-1.5 text-sm text-muted-foreground no-underline hover:text-foreground", className)} {...props}>
      <ArrowLeft aria-hidden className="size-4" />{children}
    </Link>
  );
}

/** There is nothing here, why, and what to do about it. */
export function Empty({ className, icon: Icon = Inbox, children, ...props }: React.ComponentProps<"div"> & { icon?: LucideIcon }) {
  return (
    <div data-slot="empty" className={cn("mx-auto flex max-w-md flex-col items-center gap-3 px-4 py-8 text-center text-sm text-balance text-muted-foreground", "in-data-[slot=section]:mx-0 in-data-[slot=section]:max-w-none in-data-[slot=section]:items-start in-data-[slot=section]:p-0 in-data-[slot=section]:text-left", className)} {...props}>
      <span aria-hidden className="in-data-[slot=section]:hidden grid size-10 place-items-center rounded-lg border bg-muted text-muted-foreground"><Icon className="size-5" /></span>
      <p>{children}</p>
    </div>
  );
}

/** How something went, right after somebody did it. It is always there, because screen readers only tell what changes. */
export function Outcome({ ok = false, className, children, ...props }: React.ComponentProps<"p"> & { ok?: boolean }) {
  const Icon = ok ? CircleCheck : CircleAlert;
  return (
    <p data-slot="outcome" className={cn("flex items-start gap-2 text-sm font-medium empty:hidden", ok ? "text-success" : "text-destructive", className)} {...props}>
      {children && <><Icon aria-hidden className="mt-0.5 size-4 shrink-0" /><span className="min-w-0">{children}</span></>}
    </p>
  );
}

const signs: Record<Tone, { icon: LucideIcon; box: string; sign: string }> = {
  neutral: { icon: Info, box: "bg-card", sign: "text-muted-foreground" },
  info: { icon: Info, box: "border-primary/25 bg-primary/5", sign: "text-primary" },
  good: { icon: CircleCheck, box: "border-success/25 bg-success/5", sign: "text-success" },
  warn: { icon: TriangleAlert, box: "border-warning/30 bg-warning/6", sign: "text-warning" },
  bad: { icon: CircleAlert, box: "border-destructive/30 bg-destructive/5", sign: "text-destructive" },
};

/** Something to know before going on. */
export function Notice({ tone = "warn", className, children, ...props }: React.ComponentProps<"div"> & { tone?: Tone; children: ReactNode }) {
  const { icon: Icon, box, sign } = signs[tone];
  return (
    <div data-slot="notice" className={cn("mt-4 flex gap-3 rounded-lg border px-4 py-3 text-sm", box, className)} {...props}>
      <Icon aria-hidden className={cn("mt-0.5 size-4 shrink-0", sign)} />
      <div className="min-w-0 space-y-1 wrap-anywhere">{children}</div>
    </div>
  );
}

/** Buttons next to each other. */
export function Actions({ className, ...props }: React.ComponentProps<"div">) {
  return <div data-slot="actions" className={cn("mt-5 flex flex-wrap items-center gap-2.5", className)} {...props} />;
}

/** Names and what they are, for one thing. */
export function Facts({ className, ...props }: React.ComponentProps<"dl">) {
  return (
    <dl
      data-slot="facts"
      className={cn(
        "mt-4 max-w-lg divide-y text-sm [&>div]:flex [&>div]:justify-between [&>div]:gap-4 [&>div]:py-2 [&>div:first-child]:pt-0 [&>div:last-child]:pb-0",
        "[&_dd]:text-right [&_dd]:wrap-anywhere [&_dt]:shrink-0 [&_dt]:text-muted-foreground",
        "[&>[data-long]]:block [&>[data-long]_dd]:text-left [&>[data-long]_dd]:whitespace-pre-wrap",
        className,
      )}
      {...props}
    />
  );
}

/** Two or three views of the same page. The open one looks pressed. */
export function Views({ className, ...props }: React.ComponentProps<"nav">) {
  return (
    <nav
      data-slot="views"
      className={cn(
        "my-5 flex w-fit max-w-full flex-wrap gap-0.5 rounded-lg border bg-muted p-[3px] text-sm font-medium",
        "[&_a]:rounded-md [&_a]:px-3 [&_a]:py-1 [&_a]:text-muted-foreground [&_a]:no-underline [&_a:hover]:text-foreground pointer-coarse:[&_a]:py-2",
        "[&_a[aria-current]]:bg-card [&_a[aria-current]]:text-foreground [&_a[aria-current]]:shadow-xs",
        className,
      )}
      {...props}
    />
  );
}

/** The next part of a long list. */
export function Next({ className, ...props }: React.ComponentProps<typeof Link>) {
  return <Link data-slot="next" className={cn("mt-4 inline-block text-sm font-medium", className)} {...props} />;
}

/** Words that somebody wrote, with their line breaks. */
export const prose = "mt-3 block max-w-prose text-sm whitespace-pre-wrap wrap-anywhere";

/** The place of something that cannot be shown. */
export const blank = "max-w-none rounded-lg border border-dashed border-input bg-muted/40";

/** A few numbers that matter most, side by side. */
export function Figures({ className, ...props }: React.ComponentProps<"dl">) {
  return (
    <dl
      data-slot="figures"
      className={cn(
        "mt-6 grid grid-cols-[repeat(auto-fit,minmax(9rem,1fr))] gap-3 [&>div]:flex [&>div]:flex-col [&>div]:justify-between [&>div]:gap-2 [&>div]:rounded-xl [&>div]:border [&>div]:bg-card [&>div]:p-4 [&>div]:shadow-xs",
        "[&_dd]:text-2xl [&_dd]:leading-none [&_dd]:font-semibold [&_dd]:tracking-tight [&_dt]:text-[0.8125rem] [&_dt]:text-muted-foreground",
        className,
      )}
      {...props}
    />
  );
}
