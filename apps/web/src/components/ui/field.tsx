import { ChevronDown } from "lucide-react";
import { cn } from "@/lib/cn";

const control =
  "w-full min-w-0 rounded-md border border-input bg-card px-3 text-base font-normal text-foreground shadow-xs transition-[border-color,box-shadow] outline-none placeholder:text-muted-foreground placeholder:opacity-100 focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/35 disabled:cursor-not-allowed disabled:opacity-50 md:text-sm";

export function Input({ className, ...props }: React.ComponentProps<"input">) {
  return (
    <input
      data-slot="input"
      className={cn(control, "h-9 py-1 file:mr-3 file:h-full file:rounded-sm file:border-0 file:bg-muted file:px-2.5 file:text-sm file:font-medium file:text-foreground pointer-coarse:h-11", className)}
      {...props}
    />
  );
}

export function Textarea({ className, ...props }: React.ComponentProps<"textarea">) {
  return <textarea data-slot="textarea" className={cn(control, "min-h-18 py-2", className)} {...props} />;
}

/** The menu of the browser: it works with every keyboard, screen reader and phone. */
export function Select({ className, ...props }: React.ComponentProps<"select">) {
  return (
    <span className="relative block w-full min-w-0 has-[select:disabled]:opacity-50">
      <select data-slot="select" className={cn(control, "h-9 appearance-none truncate py-1 pr-9 pointer-coarse:h-11", className)} {...props} />
      <ChevronDown aria-hidden className="pointer-events-none absolute top-1/2 right-3 size-4 -translate-y-1/2 text-muted-foreground" />
    </span>
  );
}

const field = "flex w-full min-w-0 flex-col gap-1.5 text-sm font-medium";

/** A name and what to fill in below it. */
export function FormField({ className, ...props }: React.ComponentProps<"label">) {
  return <label data-slot="field" className={cn(field, className)} {...props} />;
}

/** The same for something that is more than one control, and has its own <label>. */
export function FormFieldBox({ className, ...props }: React.ComponentProps<"div">) {
  return <div data-slot="field" className={cn(field, className)} {...props} />;
}

/** One choice, with a box in front of the words. */
export function Check({ className, ...props }: React.ComponentProps<"label">) {
  return <label data-slot="check" className={cn("flex items-start gap-2.5 py-1.5 text-sm pointer-coarse:py-2.5", className)} {...props} />;
}

export function Checkbox({ className, type = "checkbox", ...props }: React.ComponentProps<"input">) {
  return <input type={type} data-slot="checkbox" className={cn("mt-0.5 size-4 shrink-0 accent-primary", className)} {...props} />;
}

export function FieldSet({ className, ...props }: React.ComponentProps<"fieldset">) {
  return <fieldset data-slot="field-set" className={cn("flex w-full min-w-0 flex-col gap-3 text-sm [&>legend]:mb-2 [&>legend]:font-medium", className)} {...props} />;
}

/** Explains a field or what is next to it. */
export function Hint({ as: Tag = "p", className, ...props }: React.ComponentProps<"p"> & { as?: "p" | "small" | "span" }) {
  return <Tag data-slot="hint" className={cn("text-[0.8125rem] leading-normal font-normal text-muted-foreground empty:hidden", className)} {...props} />;
}

/** Fields below each other. */
export const stacked = "flex max-w-md flex-col items-start gap-4 text-sm";

/** Fields beside each other, as long as there is room. */
export const inline = "flex flex-wrap items-end gap-3 text-sm [&>[data-slot=field]]:w-auto [&>[data-slot=field]]:flex-[0_1_17rem] [&>[role=status]]:basis-full";
