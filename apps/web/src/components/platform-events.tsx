import Link from "next/link";
import { actor, facts, sentence, type PlatformEvent } from "@/lib/platform";
import { LocalDate } from "./local-date";
import { Item, ItemContent, ItemList, ItemMeta } from "./ui/item";
import { Badge } from "./ui/badge";

/** Entries of the log of the platform. */
export function PlatformEventList({ events, ofOne }: { events: PlatformEvent[]; ofOne?: boolean }) {
  return (
    <ItemList>
      {events.map((e) => (
        <Item key={e.id}>
          <ItemContent>
            <strong>{actor(e)}</strong> {sentence(e)}
            {e.tenant_id && !ofOne && <small><Link href={`/platform/tenants/${e.tenant_id}`}>{e.tenant_name}</Link></small>}
            {e.about && <small>{e.about}</small>}
            {facts(e).map((text) => <small key={text}>{text}</small>)}
          </ItemContent>
          {e.outcome === "denied" && <Badge tone="bad">Refused</Badge>}
          <ItemMeta><LocalDate value={e.occurred_at} time /></ItemMeta>
        </Item>
      ))}
    </ItemList>
  );
}
