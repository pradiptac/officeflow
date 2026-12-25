"use client";

/** A date in the language and time zone of the reader, which the server does not know. */
export function LocalDate({ value }: { value: string }) {
  return <time dateTime={value} suppressHydrationWarning>{new Date(value).toLocaleDateString(undefined, { dateStyle: "medium" })}</time>;
}
