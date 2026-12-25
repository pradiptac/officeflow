"use client";

import { useRouter } from "next/navigation";
import { useEffect, useRef, useState, type RefObject } from "react";
import { call, unknownProblem } from "@/lib/form";
import styles from "./ui.module.css";

/** Something that is changed as a draft and then published as a version. */
type Versioned = { revision: number; version: number | null; has_draft: boolean; active: boolean };
type Request = [method: string, path: string, body: object];

/**
 * Keeps what is entered until it is saved. start makes the form of what the server knows;
 * after saving it also gets the form that was sent, if nobody else has changed anything
 * since then.
 */
export function useDraft<T extends Versioned, F extends object>(loaded: T, path: string, start: (item: T, sent?: F) => F) {
  const router = useRouter();
  const [item, setItem] = useState(loaded); // as the server knows it
  const [form, setForm] = useState(() => start(loaded));
  const [dirty, setDirty] = useState(false);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(null);

  useEffect(() => {
    if (!dirty) {
      return;
    }
    const ask = (event: BeforeUnloadEvent) => event.preventDefault();
    const askLink = (event: MouseEvent) => {
      const link = (event.target as Element).closest?.("a[href]");
      if (link && !window.confirm("Leave without saving your changes?")) {
        event.preventDefault();
        event.stopPropagation();
      }
    };
    window.addEventListener("beforeunload", ask);
    document.addEventListener("click", askLink, true);
    return () => {
      window.removeEventListener("beforeunload", ask);
      document.removeEventListener("click", askLink, true);
    };
  }, [dirty]);

  function edit(change: (form: F) => Partial<F>) {
    setForm((all) => ({ ...all, ...change(all) }));
    setDirty(true);
    setResult(null);
  }

  /** Does the steps one after the other and then shows what the server has made of them. */
  async function run(done: string, ...steps: ((revision: number) => Request)[]) {
    if (busy) {
      return;
    }
    setBusy(true);
    setResult(null);
    let problem: string | undefined;
    let worked = 0;
    while (worked < steps.length && (problem = (await call(...steps[worked]!(item.revision + worked))).problem) === undefined) {
      worked++;
    }
    const now = await call<T>("GET", path);
    if (now.data && worked > 0) { // otherwise what was entered must not get lost
      setItem(now.data);
      setForm(start(now.data, now.data.revision === item.revision + worked ? form : undefined));
      setDirty(false);
    }
    setBusy(false);
    setResult(problem === undefined && now.data ? { ok: true, text: done } : { ok: false, text: problem ?? now.problem ?? unknownProblem });
    router.refresh();
  }

  return { item, form, edit, dirty, busy, run, path, result, refuse: (text: string) => setResult({ ok: false, text }) };
}

type Props = {
  editor: Pick<ReturnType<typeof useDraft<Versioned, object>>, "item" | "dirty" | "busy" | "run" | "path" | "result">;
  save: (revision: number) => Request;
  check: () => boolean; // before publishing
  effect: string; // what publishing means
  off: string; // what switching off means
};

export function DraftStatus({ editor: { item, dirty } }: Pick<Props, "editor">) {
  return (
    <div className={styles.status}>
      {item.version === null ? <span className={styles.mark}>Not published yet</span> : <span className={styles.mark}>Version {item.version} is in use</span>}
      {item.version !== null && (item.has_draft || dirty) && <span className={styles.mark}>Has unpublished changes</span>}
      {!item.active && <span className={styles.mark} data-tone="bad">Switched off</span>}
    </div>
  );
}

/** The buttons at the end of the form. The first one sends it. */
export function DraftActions({ editor: { item, dirty, busy, run, path, result }, save, check, effect, off }: Props) {
  const publishing = useRef<HTMLDialogElement>(null);
  const publish = (revision: number): Request => ["POST", `${path}/publish`, { revision }];
  return (
    <>
      <div className={styles.actions}>
        <button className={styles.primary} aria-disabled={busy}>Save draft</button>
        {(item.has_draft || dirty) && <button type="button" className={styles.quiet} aria-disabled={busy} onClick={() => check() && publishing.current?.showModal()}>Publish</button>}
        {item.version !== null && !dirty && (
          <button type="button" className={styles.quiet} aria-disabled={busy} onClick={() => void run(item.active ? off : "Switched on.", (revision) => ["PATCH", path, { revision, active: !item.active }])}>
            {item.active ? "Switch off" : "Switch on"}
          </button>
        )}
      </div>
      <p role="status" className={result?.ok === false ? styles.problem : styles.done}>{result?.text}</p>
      <dialog ref={publishing} className={styles.dialog} aria-label="Publish this version?">
        <h2>Publish this version?</h2>
        <p>{effect} A published version can never be changed, only followed by another one.</p>
        <div className={styles.actions}>
          <button
            type="button"
            className={styles.primary}
            onClick={() => {
              publishing.current?.close();
              void run("Published.", ...(dirty ? [save, publish] : [publish]));
            }}
          >
            Publish
          </button>
          <button type="button" className={styles.quiet} onClick={() => publishing.current?.close()}>Cancel</button>
        </div>
      </dialog>
    </>
  );
}

/** A closed field cannot tell what is wrong with it. */
export function reportAll(form: RefObject<HTMLFormElement | null>): boolean {
  form.current?.querySelectorAll("details").forEach((d) => (d.open ||= d.querySelector(":invalid") !== null));
  return form.current?.reportValidity() ?? false;
}
