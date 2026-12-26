import Link from "next/link";
import type { MyTask } from "@/lib/types";
import { isLate, request } from "@/lib/workflow";
import { LocalDate } from "./local-date";
import { Item, ItemAside, ItemContent, ItemList, ItemMeta } from "./ui/item";
import { Badge } from "./ui/badge";

/** Tasks that wait for the signed-in person. They are answered on the page of the document. */
export function TaskList({ tasks }: { tasks: MyTask[] }) {
  return (
    <ItemList>
      {tasks.map((t) => (
        <Item key={t.id}>
          <ItemContent>
            <Link href={`/documents/${t.document.id}`}>{t.document.title}</Link>
            <small>{request(t)}{t.for && `, instead of ${t.for.name}`}</small>
          </ItemContent>
          <ItemAside>{t.workflow}<small>{t.document.number}</small></ItemAside>
          {t.due_at === null ? (
            <ItemMeta>since <LocalDate value={t.created_at} /></ItemMeta>
          ) : isLate(t.due_at) ? (
            <Badge tone="bad">Was due on <LocalDate value={t.due_at} /></Badge>
          ) : (
            <ItemMeta>due on <LocalDate value={t.due_at} /></ItemMeta>
          )}
        </Item>
      ))}
    </ItemList>
  );
}
