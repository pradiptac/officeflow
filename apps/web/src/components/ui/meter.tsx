import { cn } from "@/lib/cn";

/** How much of something is used, or done. */
export function Meter({ full, className, ...props }: React.ComponentProps<"progress"> & { full?: boolean }) {
  return (
    <progress
      data-slot="meter"
      className={cn(
        "my-2 block h-2.5 w-full max-w-lg appearance-none overflow-hidden rounded-full bg-muted [&::-webkit-progress-bar]:bg-transparent",
        "[&::-webkit-progress-value]:rounded-full [&::-webkit-progress-value]:bg-current [&::-moz-progress-bar]:rounded-full [&::-moz-progress-bar]:bg-current",
        full ? "text-destructive" : "text-[color-mix(in_oklab,var(--primary)_82%,var(--success))]",
        className,
      )}
      {...props}
    />
  );
}
