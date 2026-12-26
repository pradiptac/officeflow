import type { Tag } from "@/lib/types";
import { FormField, Hint, Input, Textarea } from "./ui/field";

/** The name and the synonyms of a tag. */
export function TagWords({ tag }: { tag?: Tag }) {
  return (
    <>
      <FormField>
        Name
        <Input name="name" defaultValue={tag?.name} required maxLength={100} autoComplete="off" />
      </FormField>
      <FormField>
        Other words for it, one per line (optional)
        <Textarea name="synonyms" data-as="lines" defaultValue={tag?.synonyms.join("\n")} rows={3} />
        <Hint as="small">Whoever types one of these words finds the tag.</Hint>
      </FormField>
    </>
  );
}
