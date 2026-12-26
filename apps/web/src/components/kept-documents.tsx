import Link from "next/link";
import type { ReactNode } from "react";
import type { Document, Page } from "@/lib/types";
import { DocumentList } from "./document-list";
import styles from "./ui.module.css";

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
      {documents.length > 0 ? <DocumentList documents={documents} extra={extra} /> : hidden === 0 && <p className={styles.empty}>There are no documents yet.</p>}
      {hidden > 0 && <p className={styles.hint}>{hidden === 1 ? "1 more document is" : `${hidden} more documents are`} not listed, because {hidden === 1 ? "it is" : "they are"} in the trash or you do not have access.</p>}
      {next_cursor && <Link className={styles.next} href={`${page}?${new URLSearchParams({ cursor: next_cursor })}`}>Next page</Link>}
    </>
  );
}
