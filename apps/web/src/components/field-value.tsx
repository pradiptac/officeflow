"use client";

import Link from "next/link";
import type { Field, Value } from "@/lib/types";
import { LocalDate } from "./local-date";

/** A saved value, written the way the reader is used to. */
export function FieldValue({ field, value, references }: { field: Field; value: Value; references: Record<string, string> }) {
  const text = Array.isArray(value) ? value.join(", ") : String(value);
  switch (field.type) {
    case "checkbox":
      return value ? "Yes" : "No";
    case "number":
      return text;
    case "decimal":
    case "currency": {
      const digits = { minimumFractionDigits: field.decimals ?? 0, maximumFractionDigits: field.decimals ?? 0 };
      const style = field.type === "currency" ? ({ style: "currency", currency: field.currency } as const) : {};
      return <span suppressHydrationWarning>{new Intl.NumberFormat(undefined, { ...style, ...digits }).format(text as `${number}`)}</span>;
    }
    case "date":
      return <LocalDate value={`${text}T00:00:00`} />; // this day everywhere
    case "datetime":
      return <LocalDate value={text} time />;
    case "user":
    case "department":
    case "group":
      return references[text] ?? "No longer exists";
    case "document":
      return references[text] ? <Link href={`/documents/${text}`}>{references[text]}</Link> : "A document that you cannot see";
  }
  return text;
}
