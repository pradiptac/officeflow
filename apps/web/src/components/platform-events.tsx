import Link from "next/link";
import { actor, facts, sentence, type PlatformEvent } from "@/lib/platform";
import { LocalDate } from "./local-date";
import styles from "./ui.module.css";

/** Entries of the log of the platform. */
export function PlatformEventList({ events, ofOne }: { events: PlatformEvent[]; ofOne?: boolean }) {
  return (
    <ul className={styles.list}>
      {events.map((e) => (
        <li key={e.id} className={styles.row}>
          <span className={styles.what}>
            <strong>{actor(e)}</strong> {sentence(e)}
            {e.tenant_id && !ofOne && <small><Link href={`/platform/tenants/${e.tenant_id}`}>{e.tenant_name}</Link></small>}
            {e.about && <small>{e.about}</small>}
            {facts(e).map((text) => <small key={text}>{text}</small>)}
          </span>
          {e.outcome === "denied" && <span className={styles.mark} data-tone="bad">Refused</span>}
          <span className={styles.when}><LocalDate value={e.occurred_at} time /></span>
        </li>
      ))}
    </ul>
  );
}
