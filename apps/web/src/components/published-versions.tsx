import Link from "next/link";
import { LocalDate } from "./local-date";
import { Section } from "./ui/section";
import { Item, ItemContent, ItemList } from "./ui/item";
import { Badge } from "./ui/badge";

type Props = { path: string; versions: { number: number; published_at: string; published_by: string }[]; current: number | null };

export function PublishedVersions({ path, versions, current }: Props) {
  return (
    <Section title="Published versions">
      <ItemList>
        {versions.map((v) => (
          <Item key={v.number}>
            <ItemContent>
              <Link href={`${path}?version=${v.number}`}>Version {v.number}</Link>
              <small>{v.published_by}, <LocalDate value={v.published_at} /></small>
            </ItemContent>
            {v.number === current && <Badge tone="good">In use</Badge>}
          </Item>
        ))}
      </ItemList>
    </Section>
  );
}
