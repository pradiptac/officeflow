import { cn } from "@/lib/cn";

/** A part of a whole as a ring with the number in it. Screen readers get the same as a <progress>. */
export function Ring({ share, full, className, ...props }: Omit<React.ComponentProps<"progress">, "value" | "max"> & { share: number; full?: boolean }) {
  const percent = Math.min(Math.max(share, 0), 1) * 100;
  return (
    <span data-slot="ring" className={cn("relative grid size-24 shrink-0 place-items-center", className)}>
      <progress className="sr-only" max={100} value={percent} {...props} />
      <svg aria-hidden viewBox="0 0 40 40" className="absolute inset-0 size-full -rotate-90 fill-none">
        <circle cx="20" cy="20" r="17" strokeWidth="4" className="stroke-accent" />
        {percent > 0 && <circle cx="20" cy="20" r="17" strokeWidth="4" strokeLinecap="round" pathLength={100} strokeDasharray={`${Math.max(percent, 0.5)} 100`} className={full ? "stroke-destructive" : "stroke-[color-mix(in_oklab,var(--primary)_82%,var(--success))]"} />}
      </svg>
      <span aria-hidden className="relative text-lg font-bold tracking-tight tabular-nums">{percent > 0 && percent < 1 ? "<1" : Math.floor(percent)}%</span>
    </span>
  );
}
