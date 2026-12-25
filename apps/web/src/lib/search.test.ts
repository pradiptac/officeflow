import { afterEach, expect, it, vi } from "vitest";
import { amount, comparisonOf, day, found, fromAddress, limits, moment, searchPath, textNote, toRequest } from "./search";
import type { Field } from "./types";

afterEach(() => vi.unstubAllEnvs());

const fields: Field[] = [
  { key: "sum", label: "Sum", type: "currency" },
  { key: "count", label: "Count", type: "number" },
  { key: "paid", label: "Paid", type: "checkbox" },
  { key: "city", label: "City", type: "text" },
];

it("keeps a search in the address", () => {
  const search = { q: "a & b=c", kind: "pdf", template: "t1", created_from: "2026-01-01T00:00:00Z", fields: { sum: { from: "5.50", to: "7" }, paid: { is: "false" } } };
  const path = searchPath(search);
  expect(path).toBe("/search?q=a+%26+b%3Dc&template=t1&kind=pdf&created_from=2026-01-01T00%3A00%3A00Z&is.paid=false&from.sum=5.50&to.sum=7");
  expect(fromAddress(Object.fromEntries(new URLSearchParams(path.split("?")[1])))).toEqual(search);
  expect(limits(search)).toBe(5);
});

it("leaves out what is empty or unknown", () => {
  expect(searchPath({ q: "  ", owner: "", fields: { sum: { from: "" } } })).toBe("/search");
  expect(searchPath({ fields: { sum: { from: "5" } } })).toBe("/search"); // without its template
  expect(searchPath({ q: "x" }, "next")).toBe("/search?q=x&cursor=next");
  expect(fromAddress({ q: " ", cursor: "x", other: "y", "from.": "1", "above.sum": "1", "from.sum": undefined, constructor: "z" })).toEqual({ fields: {} });
  expect(limits({ q: "x", sort: "newest", fields: { sum: { from: "5" } } })).toBe(0);
});

it("sends values as the API knows them", () => {
  const compared = { sum: { from: "5.5" }, count: { from: "0", to: "10" }, paid: { is: "false" }, gone: { is: "x" } };
  expect(toRequest({ q: "x", template: "t1", fields: compared }, fields)).toEqual({
    q: "x",
    template: "t1",
    fields: [{ key: "sum", from: "5.5" }, { key: "count", from: 0, to: 10 }, { key: "paid", values: [false] }, { key: "gone", values: ["x"] }],
  });
  expect(toRequest({ q: "x", fields: compared }, fields)).toEqual({ q: "x" });
  expect(fields.map(comparisonOf)).toEqual(["between", "between", "is", null]);
});

it("uses the days of the reader", () => {
  vi.stubEnv("TZ", "Europe/Berlin"); // summer time begins on 29 March 2026
  expect([moment("2026-03-29"), moment("2026-03-29", true), moment("")]).toEqual(["2026-03-28T23:00:00Z", "2026-03-29T22:00:00Z", ""]);
  expect([day("2026-03-28T23:00:00Z"), day("2026-03-29T22:00:00Z", true), day("nonsense"), day(undefined)]).toEqual(["2026-03-29", "2026-03-29", "", ""]);
});

it("explains where the words were found", () => {
  const pieces = (...texts: string[]) => texts.map((text) => ({ text, hit: true }));
  const document = { tags: [{ id: "1", name: "Invoice" }] };
  expect(found(document, [{ in: "tags", pieces: pieces("Invoice") }, { in: "tags", pieces: pieces("Bill") }, { in: "content", pieces: pieces("a") }])).toEqual([
    { place: "Another word for a tag", cut: false, pieces: pieces("Bill") },
    { place: "In the file", cut: true, pieces: pieces("a") },
  ]);
});

it("says how many there are as far as it is known", () => {
  expect([amount(0, true, false), amount(1, true, false), amount(20, true, false)]).toEqual(["Nothing found", "1 document", "20 documents"]);
  expect([amount(20, true, true), amount(20, false, true), amount(7, false, false), amount(1, false, false)]).toEqual(["The first 20 documents", "The next 20 documents", "The last 7 documents", "The last document"]);
});

it("tells when the text of a file is not known", () => {
  const note = (state: "waiting" | "read" | "nothing" | "failed", problem = "", incomplete = false) => textNote({ state, problem, incomplete });
  expect(note("read")).toBeNull();
  expect(note("read", "", true)).toMatch(/only the first part/);
  expect(note("waiting")).toMatch(/^The text of this file has not been read yet\. Until then: the search finds/);
  expect(note("nothing")).toMatch(/^No text was found/);
  expect(note("failed", "HAS_PASSWORD")).toMatch(/password/);
  expect(note("failed", "READER_STOPPED")).toMatch(/too large/);
  expect(note("failed", "SOMETHING_NEW")).toMatch(/could not be read/);
});
