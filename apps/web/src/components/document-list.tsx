import Link from "next/link";
import type { ReactNode } from "react";
import type { Document } from "@/lib/types";
import { chosenName } from "@/lib/documents";
import { mark } from "@/lib/workflow";
import { LocalDate } from "./local-date";
import { TagLinks } from "./tag-links";
import { Item, ItemAside, ItemContent, ItemList, ItemMeta } from "./ui/item";
import { Checkbox } from "./ui/field";
import { FileType } from "./ui/file-type";
import { Badge } from "./ui/badge";

/** Documents as rows. extra adds something at the end of each row, choose a checkbox to those that the user may move. */
export function DocumentList({ documents, choose, extra }: { documents: Document[]; choose?: boolean; extra?: (d: Document) => ReactNode }) {
  return (
    <ItemList>
      {documents.map((d) => (
        <Item key={d.id}>
          {choose && <Checkbox name={chosenName} value={d.id} aria-label={`Choose ${d.title}`} disabled={!d.can_edit && !d.can_manage} />}
          <FileType name={d.version.name} />
          <ItemContent>
            <Link href={`/documents/${d.id}`}>{d.title}</Link>
            <small>{d.number}{d.template && `, ${d.template.name}`}</small>
            <TagLinks tags={d.tags} />
          </ItemContent>
          {mark(d.workflow, d.version.number) && <Badge tone={d.workflow?.state === "approved" ? "good" : "info"}>{mark(d.workflow, d.version.number)}</Badge>}
          {d.classification === "confidential" && <Badge tone="warn">Confidential</Badge>}
          {d.archived_at && <Badge>Archived</Badge>}
          {d.legal_hold && <Badge tone="warn">Legal hold</Badge>}
          {d.destruction && <Badge tone={d.destruction.due_at ? "bad" : "warn"}>{d.destruction.due_at ? "Will be destroyed" : "Destruction requested"}</Badge>}
          <ItemAside>{d.department?.name ?? "No department"}{d.folder && ` / ${d.folder.name}`}<small>{d.owner.name}</small></ItemAside>
          <ItemMeta><LocalDate value={d.deleted_at ?? d.updated_at} /></ItemMeta>
          {extra?.(d)}
        </Item>
      ))}
    </ItemList>
  );
}
