import type { Document, Named, RetentionRule, Template } from "./types";

const units = { day: "day", month: "month", year: "year" } as const;

/** How long a rule keeps documents, as a sentence without a full stop. */
export function describePeriod({ period, template, field_label }: Pick<RetentionRule, "period" | "template" | "field_label">): string {
  const { starts, counts_from, amount, unit } = period;
  if (amount === null || unit === null) {
    return "Forever";
  }
  const length = `${amount} ${units[unit]}${amount === 1 ? "" : "s"}`;
  if (starts === "field") {
    const field = field_label === null ? "a field that no longer exists" : `“${field_label}”`;
    const from = { day: "", year: "the end of the year of ", financial_year: "the end of the financial year of " }[counts_from];
    return `${length} from ${from}${field}${template ? ` (${template.name})` : ""}`;
  }
  const event = starts === "archived" ? "it is archived" : "it is added";
  return `${length} from ${{ day: "the day when", year: "the end of the year in which", financial_year: "the end of the financial year in which" }[counts_from]} ${event}`;
}

/** What is known about the end if there is no date. */
export const withoutEnd = ({ starts, forever }: NonNullable<Document["retention"]>): string =>
  forever ? "Forever" : starts === "archived" ? "Counts from when it is archived" : "The date that it counts from is missing";

/** The published fields with a date, which a period can begin with. */
export const dateFields = (templates: Template[]): (Named & { fields: { key: string; label: string }[] })[] =>
  templates.flatMap(({ id, name, definition }) => {
    const fields = (definition?.fields ?? []).filter((f) => f.type === "date").map(({ key, label }) => ({ key, label }));
    return fields.length > 0 ? [{ id, name, fields }] : [];
  });

/** The rules to choose from. Without a template, one that begins with a field makes no sense. */
export const rulesFor = (rules: RetentionRule[], template?: string): Named[] =>
  rules.filter(({ active, period }) => active && (period.starts !== "field" || (template !== undefined && period.template_id === template))).map(({ id, name }) => ({ id, name }));

export const documentCount = (n: number) => (n === 1 ? "1 document" : `${n} documents`);
