"use client";

import { useCallback, useEffect, useState, useSyncExternalStore } from "react";
import { call } from "@/lib/form";
import { size } from "@/lib/storage";
import type { Opened } from "@/lib/types";
import { LocalDate } from "./local-date";
import { Pages } from "./pages";
import { Preview } from "./preview";
import styles from "./ui.module.css";

type Reply = { needs: "" | "password" | "email"; organization: string; visit: Opened | null };

const onHash = (changed: () => void) => {
  addEventListener("hashchange", changed);
  return () => removeEventListener("hashchange", changed);
};

/** The page for people without an account. The secret of the link stays in the browser: the part after # is never sent with an address. */
export function Visitor() {
  const token = useSyncExternalStore(onHash, () => location.hash.slice(1), () => null);
  return token === null ? <Frame><p className={styles.empty}>Opening the document…</p></Frame> : <Door key={token} token={token} />;
}

function Frame({ organization, children }: { organization?: string; children: React.ReactNode }) {
  return (
    <div className={styles.shell}>
      <header className={styles.bar}><p className={styles.tenant}>{organization ?? "Corporate DMS"}</p></header>
      <main id="content" className={styles.sheet}>{children}</main>
    </div>
  );
}

function Door({ token }: { token: string }) {
  const [reply, setReply] = useState<Reply | null>(null);
  const [problem, setProblem] = useState<string | null>(null);

  const open = useCallback(async (more: object = {}) => {
    const answer = await call<Reply>("POST", "/external-links/open", { token, ...more });
    if (answer.problem !== undefined) {
      return answer;
    }
    if (answer.data.visit) {
      sessionStorage.setItem("visit", JSON.stringify([token, answer.data.organization, answer.data.visit.id])); // for "reload"
    }
    setReply(answer.data);
    return null;
  }, [token]);

  useEffect(() => {
    let gone = false;
    void (async () => {
      const [before, organization = "", id] = JSON.parse(sessionStorage.getItem("visit") ?? "[]") as string[];
      const visit = before === token ? (await call<Opened>("GET", `/external-links/visits/${id}`)).data : undefined;
      if (gone) {
        return;
      }
      if (visit) {
        setReply({ needs: "", organization, visit });
        return;
      }
      const failed = await open();
      if (!gone && failed) {
        setProblem(failed.problem);
      }
    })();
    return () => { gone = true; };
  }, [open, token]);

  if (problem !== null) {
    return <Frame><h1>This document cannot be opened</h1><p role="alert" className={styles.intro}>{problem}</p></Frame>;
  }
  if (reply === null) {
    return <Frame><p className={styles.empty}>Opening the document…</p></Frame>;
  }
  if (reply.visit) {
    return <Frame organization={reply.organization}><Shown visit={reply.visit} onEnd={setProblem} /></Frame>;
  }
  return (
    <Frame organization={reply.organization}>
      <h1>A document for you</h1>
      {reply.needs === "password" ? <Password open={open} /> : <Code token={token} open={open} />}
    </Frame>
  );
}

type Open = (more: object) => Promise<{ problem: string } | null>;

/** Sends one field and shows what is wrong with it. */
function Ask({ label, submit, children, onAnswer }: { label: string; submit: string; children: React.ReactNode; onAnswer: (value: string) => Promise<string | null> }) {
  const [problem, setProblem] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  return (
    <form
      className={`${styles.form} ${styles.after}`}
      onSubmit={async (event) => {
        event.preventDefault();
        if (busy) {
          return;
        }
        const value = String(new FormData(event.currentTarget).get("value"));
        setBusy(true);
        setProblem(null);
        setProblem(await onAnswer(value));
        setBusy(false);
      }}
    >
      <label className={styles.field}>{label}{children}</label>
      <button className={styles.primary} aria-disabled={busy}>{submit}</button>
      <p role="alert" className={styles.problem}>{problem}</p>
    </form>
  );
}

function Password({ open }: { open: Open }) {
  return (
    <>
      <p className={styles.intro}>It is protected with a password. The person who sent you the link knows it.</p>
      <Ask label="Password" submit="Open" onAnswer={async (password) => (await open({ password }))?.problem ?? null}>
        <input type="password" name="value" required autoComplete="off" />
      </Ask>
    </>
  );
}

function Code({ token, open }: { token: string; open: Open }) {
  const [sent, setSent] = useState<{ email: string; challenge: string } | null>(null);
  if (sent === null) {
    return (
      <>
        <p className={styles.intro}>To open it, enter the email address that it was meant for. You get a code there.</p>
        <Ask
          key="email"
          label="Your email address"
          submit="Send code"
          onAnswer={async (email) => {
            const answer = await call<{ challenge: string }>("POST", "/external-links/codes", { token, email });
            if (answer.problem !== undefined) {
              return answer.problem;
            }
            setSent({ email, challenge: answer.data.challenge });
            return null;
          }}
        >
          <input type="email" name="value" required autoComplete="email" />
        </Ask>
      </>
    );
  }
  return (
    <>
      <p role="status" className={styles.intro}>If the document is meant for {sent.email}, a code with six digits is on its way there. It works for ten minutes.</p>
      <Ask key="code" label="Code" submit="Open" onAnswer={async (code) => (await open({ challenge: sent.challenge, code }))?.problem ?? null}>
        <input name="value" required inputMode="numeric" autoComplete="one-time-code" maxLength={10} />
      </Ask>
      <button type="button" className={`${styles.quiet} ${styles.next}`} onClick={() => setSent(null)}>Send another code</button>
    </>
  );
}

function Shown({ visit, onEnd }: { visit: Opened; onEnd: (problem: string) => void }) {
  const [looking, setLooking] = useState(false);
  const path = `/api/v1/external-links/visits/${visit.id}`;

  /** The link may have been stopped, or the hour may be over, since the page was opened. */
  async function still() {
    const answer = await call<Opened>("GET", `/external-links/visits/${visit.id}`);
    if (answer.problem === undefined) {
      return true;
    }
    if (answer.code === "NOT_LOGGED_IN") {
      location.reload();
    } else {
      onEnd(answer.problem);
    }
    return false;
  }

  return (
    <>
      <h1>{visit.title}</h1>
      <p className={styles.intro}>
        {visit.from && <>{visit.from} shares this document with you. </>}
        The link works until <LocalDate value={visit.expires_at} />.
        {!visit.can_download && (visit.file.pages ? " You can read it here, but not download it." : " It is only for reading here, but this type of file cannot be shown. Ask the person who sent you the link.")}
      </p>
      <dl className={styles.facts}>
        <div><dt>File</dt><dd>{visit.file.name}</dd></div>
        <div><dt>Size</dt><dd>{size(visit.file.size)}</dd></div>
        <div><dt>Added</dt><dd><LocalDate value={visit.file.created_at} /></dd></div>
      </dl>
      <div className={styles.actions}>
        {visit.can_download && <button type="button" className={styles.primary} onClick={async () => { if (await still()) { open(`${path}/content`, "_self"); } }}>Download</button>}
        {!visit.can_download && visit.file.pages && !looking && <button type="button" className={styles.primary} onClick={async () => setLooking(await still())}>Read the document</button>}
        {visit.can_download && visit.file.preview && !looking && <button type="button" className={styles.quiet} onClick={async () => setLooking(await still())}>Show it here</button>}
      </div>
      {looking && visit.can_download && <section aria-label="Preview" className={styles.section}><Preview path={`${path}/preview`} version={visit.file} /></section>}
      {looking && !visit.can_download && <section aria-label="Document" className={styles.section}><Pages path={`/external-links/visits/${visit.id}/pages`} name={visit.file.name} onProblem={still} /></section>}
    </>
  );
}
