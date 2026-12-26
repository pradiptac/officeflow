import type { Metadata } from "next";
import { DocumentList } from "@/components/document-list";
import { SearchForm } from "@/components/search-form";
import { cn } from "@/lib/cn";
import styles from "@/components/ui.module.css";
import { Empty, Next, Outcome, prose } from "@/components/ui/text";
import { ask, load, tryLoad } from "@/lib/api";
import { signedIn } from "@/lib/me";
import { loadPlaces } from "@/lib/places";
import { amount, found, fromAddress, searchPath, toRequest, type Search } from "@/lib/search";
import type { Document, Field, Named, SearchResults, Template, User } from "@/lib/types";

export const metadata: Metadata = { title: "Search" };

export default async function SearchPage({ searchParams }: { searchParams: Promise<Record<string, string | string[] | undefined>> }) {
  const params = await searchParams;
  const search = fromAddress(params);
  const cursor = String(params.cursor ?? "");
  await signedIn();
  const [places, { templates }] = await Promise.all([loadPlaces(), load<{ templates: Template[] }>("/document-templates")]);
  const choices = templates.map(({ id, name, definition }) => ({ id, name, fields: definition?.fields ?? [] }));
  const fields = choices.find((t) => t.id === search.template)?.fields ?? [];
  const asked = searchPath({ ...search, sort: undefined }) !== "/search";
  const [answer, names] = await Promise.all([
    asked ? ask<SearchResults>(`/search/advanced?${new URLSearchParams({ limit: "20", cursor })}`, toRequest(search, fields)) : null,
    namesIn(search, fields),
  ]);
  const { results = [], next_cursor = null } = answer?.data ?? {};
  const snippets = new Map(results.map((r) => [r.document.id, found(r.document, r.snippets)]));
  return (
    <>
      <h1>Search</h1>
      <SearchForm search={search} templates={choices} names={names} {...places}>
        <div role="status"><h2 id="results" className="mb-3 font-medium wrap-anywhere">{answer === null ? "What are you looking for?" : answer.problem ? "This did not work" : amount(results.length, !cursor, next_cursor !== null)}</h2></div>
        {answer === null && (
          <div className={prose}>
            <p>Type some words. All of them must be in the document: in its title, number, description, fields or tags, in its department or owner, or in the file, also if it was scanned.</p>
            <dl className={cn(styles.parts, "mt-3")}>
              <div><dt>&ldquo;annual report&rdquo;</dt><dd>In quotes: these words next to each other</dd></div>
              <div><dt>lease -draft</dt><dd>With a minus: without this word</dd></div>
              <div><dt>cont</dt><dd>The beginning of a word is enough</dd></div>
            </dl>
          </div>
        )}
        {answer?.problem && <Outcome role="alert">{answer.problem}</Outcome>}
        {answer?.code === "SEARCH_UNAVAILABLE" && <Next href="/documents">Open documents</Next>}
        {answer?.data && results.length === 0 && (
          <Empty>
            Try fewer or other words, or the beginning of a word. You only find documents that you can see, and none from the trash. New documents can take a few seconds, their text sometimes a few minutes.
          </Empty>
        )}
        {results.length > 0 && (
          <DocumentList
            documents={results.map((r) => r.document)}
            extra={(d) => (snippets.get(d.id) ?? []).map(({ place, cut, pieces }, i) => (
              <p key={i} className={styles.found}>
                <span>{place}: </span>
                {cut && "… "}{pieces.map((p, n) => (p.hit ? <mark key={n}>{p.text}</mark> : p.text))}{cut && " …"}
              </p>
            ))}
          />
        )}
        {next_cursor && <Next href={searchPath(search, next_cursor)}>Next page</Next>}
      </SearchForm>
    </>
  );
}

/** The names of what the address only has the IDs of. */
async function namesIn({ owner, tag, fields: compared }: Search, fields: Field[]): Promise<Record<string, string>> {
  const of = (type: Field["type"]) => fields.flatMap((f) => (f.type === type && compared[f.key]?.is) || []);
  const one = async (kind: string, id: string) => {
    const thing = await tryLoad<Partial<User & Document & Named>>(`/${kind}/${encodeURIComponent(id)}`);
    return thing ? [[id, thing.title || thing.name || thing.email || ""]] : [];
  };
  const people = [...of("user"), ...(owner && owner !== "me" ? [owner] : [])];
  const found = await Promise.all([...people.map((id) => one("users", id)), ...of("document").map((id) => one("documents", id)), ...(tag ? [one("tags", tag)] : [])]);
  return Object.fromEntries(found.flat());
}
