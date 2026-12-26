import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "@/lib/cn";

const badgeVariants = cva(
  "inline-flex w-fit shrink-0 items-center gap-1.5 rounded-sm border px-1.5 py-0.5 text-xs leading-4 font-medium whitespace-nowrap [&_svg]:size-3",
  {
    variants: {
      tone: {
        neutral: "bg-muted text-muted-foreground",
        info: "border-primary/20 bg-primary/8 text-primary dark:border-primary/30 dark:bg-primary/12",
        good: "border-success/20 bg-success/8 text-success dark:border-success/30 dark:bg-success/12",
        warn: "border-warning/25 bg-warning/8 text-warning dark:border-warning/30 dark:bg-warning/12",
        bad: "border-destructive/20 bg-destructive/7 text-destructive dark:border-destructive/30 dark:bg-destructive/12",
      },
    },
    defaultVariants: { tone: "neutral" },
  },
);

export type Tone = NonNullable<VariantProps<typeof badgeVariants>["tone"]>;

/** A short word about the state of something. The word says it, the colour only helps to find it. */
export function Badge({ className, tone, ...props }: React.ComponentProps<"span"> & { tone?: Tone }) {
  return <span data-slot="badge" data-tone={tone} className={cn(badgeVariants({ tone }), className)} {...props} />;
}
