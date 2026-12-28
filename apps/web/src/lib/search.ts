import type { Document, Field, SearchResults, Version } from "./types";

/** What stands in the address of a search. A missing entry means everything. */
export type Search = {
  q?: string;
  owner?: string; // "me" or an ID
  department?: string;
  folder?: string; // of the department, or an own one
  template?: string;
  tag?: string;
  classification?: string;
  kind?: string;
  workflow?: string;
  created_from?: string; // moments, because days begin at different times for each reader
  created_before?: string;
  sort?: string;
  fields: Record<string, Comparison>; // of the template
};

export type Comparison = { from?: string; to?: string; is?: string };

const simple = ["q", "owner", "department", "folder", "template", "tag", "classification", "kind", "workflow", "created_from", "created_before", "sort"] as const;
const comparisons = ["from", "to", "is"] as const;

export const kinds: Record<string, string> = {
  pdf: "PDF",
  document: "Text document",
  spreadsheet: "Spreadsheet",
  presentation: "Presentation",
  image: "Picture",
  email: "Email",
  text: "Plain text",
  other: "Something else",
};

/** Reads the address of the search page: q=words&template=ID&from.amount=5. */
export function fromAddress(params: Record<string, string | string[] | undefined>): Search {
  const search: Search = { fields: {} };
  for (const [name, given] of Object.entries(params)) {
    const value = String(given ?? "").trim();
    const known = simple.find((s) => s === name);
    const [how, key] = [name.slice(0, name.indexOf(".")), name.slice(name.indexOf(".") + 1)];
    const comparison = comparisons.find((c) => c === how);
    if (value && known) {
      search[known] = value;
    } else if (value && comparison && key) {
      search.fields[key] = { ...search.fields[key], [comparison]: value };
    }
  }
  return search;
}

/** The address for a search, always the same for the same search. */
export function searchPath({ fields, ...rest }: Partial<Search>, cursor?: string): string {
  const query = new URLSearchParams();
  for (const name of simple) {
    if (rest[name]?.trim()) {
      query.set(name, rest[name].trim());
    }
  }
  if (rest.template) {
    for (const key of Object.keys(fields ?? {}).sort()) {
      for (const how of comparisons) {
        if (fields?.[key]?.[how]) {
          query.set(`${how}.${key}`, fields[key][how]);
        }
      }
    }
  }
  if (cursor) {
    query.set("cursor", cursor);
  }
  return query.size > 0 ? `/search?${query}` : "/search";
}

/** How many limits there are besides the words and the order. */
export function limits(search: Search): number {
  const compared = search.template ? Object.values(search.fields).filter((c) => c.from || c.to || c.is).length : 0;
  return simple.filter((name) => name !== "q" && name !== "sort" && search[name]).length + compared;
}

/** What is sent to the API. fields are those of the template. */
export function toRequest({ fields: compared, ...rest }: Search, fields: Field[]) {
  const conditions = Object.entries(compared).map(([key, { from, to, is }]) => {
    const type = fields.find((f) => f.key === key)?.type;
    const value = (text: string) => (type === "number" ? Number(text) : type === "checkbox" ? text === "true" : text);
    return { key, ...(from && { from: value(from) }), ...(to && { to: value(to) }), ...(is && { values: [value(is)] }) };
  });
  return { ...rest, ...(rest.template && conditions.length > 0 && { fields: conditions }) };
}

/** How a field can be compared. Texts are found with words. */
export function comparisonOf({ type }: Pick<Field, "type">): "between" | "is" | null {
  switch (type) {
    case "text":
    case "textarea":
      return null;
    case "number":
    case "decimal":
    case "currency":
    case "date":
    case "datetime":
      return "between";
  }
  return "is";
}

const two = (n: number) => String(n).padStart(2, "0");
const dayOf = (at: Date) => `${String(at.getFullYear()).padStart(4, "0")}-${two(at.getMonth() + 1)}-${two(at.getDate())}`;

/** The moment when a day begins, for the reader; with after, when it has ended. */
export function moment(day: string, after = false): string {
  const at = new Date(`${day}T00:00:00`);
  if (after) {
    at.setDate(at.getDate() + 1);
  }
  return Number.isNaN(at.getTime()) ? "" : at.toISOString().replace(".000Z", "Z");
}

/** The day of such a moment. */
export function day(moment: string | undefined, after = false): string {
  const at = new Date(moment ?? "");
  return Number.isNaN(at.getTime()) ? "" : dayOf(new Date(at.getTime() - (after ? 1 : 0)));
}

type Snippet = SearchResults["results"][number]["snippets"][number];

const places: Record<Snippet["in"], string> = { details: "In the description or a field", tags: "Another word for a tag", file: "In the name of the file", content: "In the file" };

/** The places to show below a result. The tags themselves can be seen anyway. */
export const found = (document: Pick<Document, "tags">, snippets: Snippet[]) =>
  snippets
    .filter(({ in: place, pieces }) => place !== "tags" || !document.tags.some((t) => t.name === pieces.map((p) => p.text).join("")))
    .map(({ in: place, pieces }) => ({ place: places[place], cut: place === "content", pieces }));

/** Says how many there are, without a total that nobody knows. */
export function amount(count: number, first: boolean, more: boolean): string {
  if (first && !more) {
    return count === 0 ? "Nothing found" : count === 1 ? "1 document" : `${count} documents`;
  }
  return first ? `The first ${count} documents` : more ? `The next ${count} documents` : count === 1 ? "The last document" : `The last ${count} documents`;
}

/** Tells people when the search cannot find words of a file, or null. */
export function textNote({ state, problem, incomplete }: Version["text"]): string | null {
  const still = "The search finds this document by its title, number, tags and fields.";
  switch (state) {
    case "waiting":
      return `The text of this file has not been read yet. Until then: ${still.charAt(0).toLowerCase()}${still.slice(1)}`;
    case "nothing":
      return `No text was found in this file. ${still}`;
    case "failed":
      return `${problem === "HAS_PASSWORD" ? "This file has a password, so nobody can search its text." : problem === "READER_STOPPED" ? "This file is too large or too complicated to read its text." : "The text of this file could not be read. It may be damaged."} ${still}`;
  }
  return incomplete ? "This file is very long. The search knows only the first part of its text." : null;
}
