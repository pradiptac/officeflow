import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { LocalDate } from "@/components/local-date";
import { Back, Empty, Intro, Next } from "@/components/ui/text";
import { Section } from "@/components/ui/section";
import { Item, ItemContent, ItemList, ItemMeta } from "@/components/ui/item";
import { load } from "@/lib/api";
import { describeLink, linkProblems } from "@/lib/links";
import { signedIn } from "@/lib/me";
import type { Document, OutsideLink, Page, Visit } from "@/lib/types";

export const metadata: Metadata = { title: "Visits" };

type Props = { params: Promise<{ id: string; link: string }>; searchParams: Promise<{ cursor?: string | string[] }> };

const times = (count: number, what: string) => (count === 0 ? [] : [`${what} ${count === 1 ? "once" : `${count} times`}`]);

export default async function Visits({ params, searchParams }: Props) {
  const { id, link } = await params;
  const path = `/documents/${encodeURIComponent(id)}`;
  const cursor = String((await searchParams).cursor ?? "");
  await signedIn();
  const [document, { links }, { visits, next_cursor }] = await Promise.all([
    load<Document>(path),
    load<{ links: OutsideLink[] }>(`${path}/external-links`),
    load<Page<"visits", Visit>>(`${path}/external-links/${encodeURIComponent(link)}/visits?${new URLSearchParams({ cursor })}`),
  ]);
  const about = links.find((l) => l.id === link);
  if (!about) {
    notFound();
  }
  return (
    <>
      <Back href={path}>{document.title}</Back>
      <h1>{about.name || "Link without a note"}</h1>
      <Intro>
        {describeLink(about)}. {about.problem ? `${linkProblems[about.problem]}.` : <>It works until <LocalDate value={about.expires_at} />.</>}
      </Intro>
      <Section title="Who opened it">
        {visits.length === 0 ? (
          <Empty>{cursor ? "There are no earlier visits." : "Nobody has opened it yet."}</Empty>
        ) : (
          <ItemList>
            {visits.map((v) => (
              <Item key={v.id}>
                <ItemContent>
                  {v.email || "Somebody with the link"}
                  <small>{!about.can_download && !v.email && `Visit ${v.code}, as on the pages. `}{[...times(v.views, "Looked at"), ...times(v.downloads, "downloaded")].join(", ").replace(/^d/, "D") || "Opened the page, but not the file"}</small>
                </ItemContent>
                <ItemMeta><LocalDate value={v.created_at} time /></ItemMeta>
              </Item>
            ))}
          </ItemList>
        )}
        {next_cursor && <Next href={`${path}/links/${link}?cursor=${next_cursor}`}>Earlier visits</Next>}
      </Section>
    </>
  );
}
