import { tryLoad } from "@/lib/api";
import type { Upload } from "@/lib/types";
import { problemOf } from "@/lib/upload";
import { LocalDate } from "./local-date";
import { Section } from "./ui/section";
import { Item, ItemContent, ItemList } from "./ui/item";

/** Earlier uploads that did not become documents, for people who did not wait for the result. */
export async function OpenUploads() {
  const uploads = (await tryLoad<{ uploads: Upload[] }>("/uploads"))?.uploads.filter((u) => u.state !== "waiting") ?? [];
  if (uploads.length === 0) {
    return null;
  }
  return (
    <Section title="Your uploads of the last days without a document">
      <ItemList>
        {uploads.map((u) => (
          <Item key={u.id}>
            <ItemContent>
              {u.name}
              <small className={problemOf(u) ? "!text-destructive" : undefined}>{problemOf(u) ?? "It is still being checked for malware."}</small>
            </ItemContent>
            <LocalDate value={u.created_at} />
          </Item>
        ))}
      </ItemList>
    </Section>
  );
}
