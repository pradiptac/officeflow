import { cn } from "@/lib/cn";

/** A question in front of the page. The browser keeps the keyboard in it and closes it with Escape. */
export function Dialog({ className, ...props }: React.ComponentProps<"dialog">) {
  return (
    <dialog
      data-slot="dialog"
      className={cn(
        "m-auto w-[min(28rem,calc(100vw-2rem))] rounded-xl border bg-popover p-6 text-sm text-foreground shadow-lg backdrop:bg-black/50",
        "[&>h2]:text-lg [&>h2]:leading-snug [&>h2]:wrap-anywhere [&>p]:mt-2 [&>p]:text-muted-foreground",
        className,
      )}
      {...props}
    />
  );
}
