"use client";

/** A date in the language and time zone of the reader, which the server does not know. */
export function LocalDate({ value, time }: { value: string; time?: boolean }) {
  const date = new Date(value);
  return (
    <time dateTime={value} suppressHydrationWarning>
      {time ? date.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" }) : date.toLocaleDateString(undefined, { dateStyle: "medium" })}
    </time>
  );
}
