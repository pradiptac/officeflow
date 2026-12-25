"use client";

import { useRouter } from "next/navigation";
import { Fragment, useEffect, useRef, useState } from "react";
import { call, toBody } from "@/lib/form";
import { dayFromNow } from "@/lib/links";
import type { LinkSettings } from "@/lib/types";
import styles from "./ui.module.css";

type Props = { path: string; version: number; pages: boolean; confidential: boolean; settings: LinkSettings };

/** Makes a link for people outside and shows its address, which nobody can see again later. */
export function LinkForm({ path, version, pages, confidential, settings }: Props) {
  const router = useRouter();
  const [made, setMade] = useState<{ url: string; password: string } | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [round, setRound] = useState(0);

  async function onSubmit(event: React.SyntheticEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) {
      return;
    }
    const body = toBody(event.currentTarget);
    setBusy(true);
    setProblem(null);
    setMade(null);
    const answer = await call<{ url: string }>("POST", path, body);
    setBusy(false);
    if (answer.problem !== undefined) {
      setProblem(answer.problem);
      return;
    }
    setMade({ url: answer.data.url, password: typeof body.password === "string" ? body.password : "" });
    setRound((n) => n + 1);
    router.refresh();
  }

  return (
    <>
      {made && <Made key={made.url} {...made} />}
      <form onSubmit={onSubmit} className={styles.form}>
        <Fragment key={round}><LinkFields version={version} pages={pages} confidential={confidential} settings={settings} /></Fragment>
        <button className={styles.primary} aria-disabled={busy}>Create link</button>
        {problem && <p role="alert" className={styles.problem}>{problem}</p>}
      </form>
    </>
  );
}

function LinkFields({ version, pages, confidential, settings }: Omit<Props, "path">) {
  const [protection, setProtection] = useState(confidential ? "email" : settings.protected ? "password" : "none");
  const [download, setDownload] = useState(true);
  return (
    <>
      <label className={styles.field}>
        What visitors can do
        <select value={download ? "download" : "read"} onChange={(event) => setDownload(event.target.value === "download")}>
          <option value="download">Read and download it</option>
          <option value="read" disabled={!pages}>Only read it in the browser</option>
        </select>
      </label>
      <input type="checkbox" name="can_download" checked={download} readOnly hidden />
      {!pages && <p className={styles.hint}>Only PDF files and pictures can be shown without a download.</p>}
      {!download && <p className={styles.hint}>They see the pages as pictures. Across each page stands their email address, or a code that you find in the list of visits.</p>}
      <label className={styles.field}>
        Who can open it
        <select value={protection} onChange={(event) => setProtection(event.target.value)}>
          {!confidential && !settings.protected && <option value="none">Everyone who has the link</option>}
          {!confidential && <option value="password">With the link and a password</option>}
          <option value="email">Only certain people, with a code by email</option>
        </select>
      </label>
      {confidential && <p className={styles.hint}>The document is confidential, so the link needs the email addresses of the people.</p>}
      {protection === "password" && (
        <label className={styles.field}>
          Password, at least 8 characters
          <input name="password" required minLength={8} maxLength={200} autoComplete="off" spellCheck={false} />
        </label>
      )}
      {protection === "email" && (
        <label className={styles.field}>
          Their email addresses, one on each line
          <textarea name="emails" data-as="lines" rows={3} required autoComplete="off" spellCheck={false} />
        </label>
      )}
      <label className={styles.field}>
        Last day
        <input type="date" name="expires_at" required defaultValue={dayFromNow(Math.min(14, settings.max_days))} min={dayFromNow(0)} max={dayFromNow(settings.max_days)} suppressHydrationWarning />
      </label>
      <label className={styles.field}>
        How many visitors can open the file (optional)
        <input type="number" name="max_loads" data-as="number" min={1} max={10000} />
      </label>
      <label className={styles.field}>
        Note for yourself, such as who gets it (optional)
        <input name="name" maxLength={200} autoComplete="off" />
      </label>
      <label className={styles.check}>
        <input type="checkbox" name="newest" /> Always give the newest version, not only version {version}
      </label>
    </>
  );
}

function Made({ url, password }: { url: string; password: string }) {
  const field = useRef<HTMLInputElement>(null);
  const [copied, setCopied] = useState(false);
  useEffect(() => field.current?.select(), []); // it also takes the focus there
  return (
    <div className={styles.made} role="group" aria-label="The new link">
      <label className={styles.field}>
        Copy the link now. It is shown only this once.
        <input ref={field} readOnly value={url} onFocus={(event) => event.target.select()} />
      </label>
      <div className={styles.actions}>
        <button
          type="button"
          className={styles.primary}
          onClick={() => {
            field.current?.select();
            navigator.clipboard.writeText(url).then(() => setCopied(true), () => setCopied(false));
          }}
        >
          Copy link
        </button>
        <span role="status" className={styles.done}>{copied && "Copied."}</span>
      </div>
      <p>{password ? "Send it yourself, and tell them the password in another way, for example by phone." : "Send it yourself. The DMS does not send it."}</p>
    </div>
  );
}
