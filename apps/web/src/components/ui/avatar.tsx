import { cn } from "@/lib/cn";

const initials = (name: string) => name.split(/[\s@.]+/).slice(0, 2).map((part) => part.charAt(0).toUpperCase()).join("");

/** The first letters of a name. The name itself stands next to it. */
export function Avatar({ name, className }: { name: string; className?: string }) {
  return <span data-slot="avatar" aria-hidden className={cn("grid size-7 shrink-0 place-items-center rounded-full bg-accent ring-2 ring-card text-xs font-semibold text-accent-foreground", className)}>{initials(name)}</span>;
}
