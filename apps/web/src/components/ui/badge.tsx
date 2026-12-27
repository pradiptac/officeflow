import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "@/lib/cn";

const badgeVariants = cva(
  "inline-flex w-fit shrink-0 items-center gap-1.5 rounded-sm px-2 py-0.5 text-xs leading-4 font-medium whitespace-nowrap [&_svg]:size-3",
  {
    variants: {
      tone: {
        neutral: "bg-muted text-muted-foreground",
        info: "bg-link/12 text-link dark:bg-link/18",
        good: "bg-primary/45 text-success dark:bg-success/16",
        warn: "bg-marker/60 text-warning dark:bg-warning/16",
        bad: "bg-destructive/11 text-destructive dark:bg-destructive/16",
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
