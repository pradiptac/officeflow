import { cn } from "@/lib/cn";

/** Things of the same kind below each other. Inside a section the lines reach its edges. */
export function ItemList({ className, ...props }: React.ComponentProps<"ul">) {
  return (
    <ul
      data-slot="item-list"
      className={cn(
        "divide-y rounded-xl bg-card shadow-xs [form+&]:mt-4 [p+&]:mt-4",
        "[[data-slot=panel]>&]:-mx-(--panel) [[data-slot=panel]>&]:rounded-none [[data-slot=panel]>&]:border-y [[data-slot=panel]>&:last-child]:rounded-b-xl [[data-slot=panel]>&]:shadow-none [[data-slot=panel]>&:first-child]:-mt-(--panel) [[data-slot=panel]>&:first-child]:border-t-0 [[data-slot=panel]>&:last-child]:-mb-(--panel) [[data-slot=panel]>&:last-child]:border-b-0",
        className,
      )}
      {...props}
    />
  );
}

export function Item({ className, ...props }: React.ComponentProps<"li">) {
  return (
    <li
      data-slot="item"
      className={cn("flex min-h-14 flex-wrap items-center gap-x-4 gap-y-1.5 px-4 py-2.5 text-sm transition-colors hover:bg-muted/50 last:rounded-b-[inherit] sm:px-(--panel,1.25rem)", className)}
      {...props}
    />
  );
}

/** What it is, with small text about it below. */
export function ItemContent({ className, ...props }: React.ComponentProps<"span">) {
  return (
    <span
      data-slot="item-content"
      className={cn("min-w-0 flex-[1_1_14rem] wrap-anywhere [&>a]:font-medium [&>a]:text-foreground [&>a]:no-underline [&>a:hover]:text-link [&>a:hover]:underline [&>small]:block [&>small]:text-[0.8125rem] [&>small]:text-muted-foreground", className)}
      {...props}
    />
  );
}

/** A second thing about it, on the right. */
export function ItemAside({ className, ...props }: React.ComponentProps<"span">) {
  return (
    <span
      data-slot="item-aside"
      className={cn("min-w-0 flex-[0_1_11rem] wrap-anywhere [&>small]:block [&>small]:text-[0.8125rem] [&>small]:text-muted-foreground", className)}
      {...props}
    />
  );
}

/** When it happened, or another short fact at the end. */
export function ItemMeta({ className, ...props }: React.ComponentProps<"span">) {
  return <span data-slot="item-meta" className={cn("min-w-24 flex-none text-[0.8125rem] text-muted-foreground tabular-nums", className)} {...props} />;
}
