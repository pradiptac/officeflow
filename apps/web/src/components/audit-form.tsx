"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useState, useTransition, type ReactNode } from "react";
import { actions, auditPath, capital, others, type Filters } from "@/lib/audit";
import { understand, unknownProblem } from "@/lib/form";
import { Reference } from "./field-inputs";
import { DayInput } from "./search-form";
import styles from "./ui.module.css";

type Props = {
  filters: Filters; // as in the address
  person?: string; // name of the one in the address
  children: ReactNode; // the entries
};

const isOther = (actor?: string) => others.some((o) => o.id === actor);

/** Everything that narrows the audit log down, and the entries beside it. */
export function AuditForm({ filters, person, children }: Props) {
  const router = useRouter();
  const [busy, start] = useTransition();
  const [open, setOpen] = useState(false); // only counts on a narrow screen
  const address = auditPath(filters);
  const fresh = { address, ...filters, somebody: Boolean(filters.actor) && !isOther(filters.actor) };
  const [form, setForm] = useState<typeof fresh>(fresh);
  if (form.address !== address) { // somebody went back, or followed a link
    setForm(fresh);
  }
  const set = (change: Partial<typeof fresh>) => setForm((all) => ({ ...all, ...change }));
  const count = Object.keys(filters).length;

  function submit(event: React.SyntheticEvent) {
    event.preventDefault();
    setOpen(false);
    const { action, actor, document, from, before, outcome } = form;
    start(() => router.push(auditPath({ action, actor, document: document?.trim(), from, before, outcome })));
  }

  return (
    <div className={styles.split}>
      <div className={styles.places}>
        <button type="button" className={styles.quiet} aria-expanded={open} onClick={() => setOpen(!open)}>Narrow down{count > 0 && ` (${count})`}</button>
        <form className={styles.narrow} data-open={open || undefined} aria-label="Narrow down" onSubmit={submit}>
          <label className={styles.field}>
            What happened
            <select value={form.action ?? ""} onChange={({ target: { value } }) => set({ action: value })}>
              <option value="">Anything</option>
              {Object.entries(actions).map(([id, group]) => (
                <optgroup key={id} label={group.name}>
                  <option value={id}>{`${group.name}: all`}</option>
                  {Object.entries(group.actions).map(([action, name]) => <option key={action} value={action}>{capital(name)}</option>)}
                </optgroup>
              ))}
            </select>
          </label>
          <label className={styles.field}>
            Who did it
            <select value={form.somebody ? "somebody" : (form.actor ?? "")} onChange={({ target: { value } }) => set({ somebody: value === "somebody", actor: value === "somebody" ? "" : value })}>
              <option value="">Anyone</option>
              <option value="somebody">One person</option>
              {others.map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}
            </select>
          </label>
          {form.somebody && <Reference key={address} type="user" label="Name of the person" input={form.actor ?? ""} hint={null} name={person} onChange={(actor) => set({ actor })} />}
          <label className={styles.field}>
            Number of a document
            <input maxLength={200} value={form.document ?? ""} onChange={({ target: { value } }) => set({ document: value })} />
          </label>
          <fieldset className={styles.range}>
            <legend>When</legend>
            <DayInput label="from" value={form.from} onChange={(from) => set({ from })} />
            <DayInput label="to" after value={form.before} onChange={(before) => set({ before })} />
          </fieldset>
          <label className={styles.check}>
            <input type="checkbox" checked={form.outcome === "denied"} onChange={({ target: { checked } }) => set({ outcome: checked ? "denied" : "" })} />
            Only what was refused
          </label>
          <div className={styles.actions}>
            <button className={styles.quiet} aria-disabled={busy}>Apply</button>
            {count > 0 && <Link href="/audit">Remove all limits</Link>}
          </div>
        </form>
      </div>
      <section aria-label="Entries" aria-busy={busy}>
        <Export key={address} filters={filters} />
        {children}
      </section>
    </div>
  );
}

/** Saves the entries as a table. It arrives completely or not at all. */
function Export({ filters }: { filters: Filters }) {
  const [state, setState] = useState<{ busy?: boolean; problem?: string; done?: string }>({});

  async function save() {
    if (state.busy) {
      return;
    }
    setState({ busy: true });
    try {
      const response = await fetch(auditPath(filters, undefined, "/api/v1/audit-events/export"));
      if (!response.ok) {
        setState({ problem: understand(response.status, await response.text()).problem });
        return;
      }
      const link = document.createElement("a");
      link.href = URL.createObjectURL(await response.blob());
      link.download = /filename="([^"]+)"/.exec(response.headers.get("Content-Disposition") ?? "")?.[1] ?? "audit-log.csv";
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 60_000);
      setState({ done: "Exported. This was written into the audit log." });
    } catch {
      setState({ problem: unknownProblem });
    }
  }

  return (
    <div className={styles.inlineForm}>
      <button type="button" className={styles.quiet} aria-disabled={state.busy} onClick={save}>{state.busy ? "Exporting…" : "Export as a table"}</button>
      <p role="status" className={state.problem ? styles.problem : styles.done}>{state.problem ?? state.done}</p>
    </div>
  );
}
