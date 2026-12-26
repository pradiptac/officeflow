import type { ReactNode } from "react";
import type { Document, Page } from "@/lib/types";
import { DocumentList } from "./document-list";
import { Empty, Next } from "./ui/text";
import { Hint } from "./ui/field";

type Props = {
  page: string;
  found: Page<"documents", Document>;
  total: number;
  cursor: string;
  extra?: (d: Document) => ReactNode;
};

/** The documents of a rule or a legal hold that the user may see. */
export function KeptDocuments({ page, found: { documents, next_cursor }, total, cursor, extra }: Props) {
  const hidden = cursor === "" && next_cursor === null && total > documents.length ? total - documents.length : 0;
  return (
    <>
      {documents.length > 0 ? <DocumentList documents={documents} extra={extra} /> : hidden === 0 && <Empty>There are no documents yet.</Empty>}
      {hidden > 0 && <Hint>{hidden === 1 ? "1 more document is" : `${hidden} more documents are`} not listed, because {hidden === 1 ? "it is" : "they are"} in the trash or you do not have access.</Hint>}
      {next_cursor && <Next href={`${page}?${new URLSearchParams({ cursor: next_cursor })}`}>Next page</Next>}
    </>
  );
}
