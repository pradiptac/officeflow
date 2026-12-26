import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "@/lib/cn";

/** Also for links that look like a button. While something is being sent, aria-disabled keeps the keyboard focus on it. */
export const buttonVariants = cva(
  "inline-flex shrink-0 items-center justify-center gap-2 rounded-md text-sm font-medium whitespace-nowrap no-underline transition-colors aria-disabled:cursor-progress aria-disabled:opacity-60 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
  {
    variants: {
      variant: {
        default: "bg-primary text-primary-foreground shadow-xs hover:bg-primary/90",
        destructive: "bg-destructive text-destructive-foreground shadow-xs hover:bg-destructive/90",
        outline: "border border-input/60 bg-card text-foreground shadow-xs hover:bg-accent hover:text-accent-foreground",
        dashed: "border border-dashed border-input bg-card text-primary hover:bg-accent",
        ghost: "text-foreground hover:bg-accent hover:text-accent-foreground",
      },
      size: {
        default: "h-9 px-4 has-[>svg]:px-3 pointer-coarse:h-11",
        sm: "h-8 px-3 has-[>svg]:px-2.5 pointer-coarse:h-10",
        icon: "size-9 pointer-coarse:size-11",
      },
    },
    defaultVariants: { variant: "default", size: "default" },
  },
);

type Props = React.ComponentProps<"button"> & VariantProps<typeof buttonVariants>;

export function Button({ className, variant, size, ...props }: Props) {
  return <button data-slot="button" className={cn(buttonVariants({ variant, size }), className)} {...props} />;
}
