"use client";

import { useRouter } from "next/navigation";
import { Fragment, useEffect, useRef, useState } from "react";
import { call, toBody } from "@/lib/form";
import { dayFromNow } from "@/lib/links";
import type { LinkSettings } from "@/lib/types";
import styles from "./ui.module.css";
import { Button } from "./ui/button";
import { Check, Checkbox, FormField, Hint, Input, Select, Textarea, stacked } from "./ui/field";
import { Actions, Outcome } from "./ui/text";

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
      <form onSubmit={onSubmit} className={stacked}>
        <Fragment key={round}><LinkFields version={version} pages={pages} confidential={confidential} settings={settings} /></Fragment>
        <Button aria-disabled={busy}>Create link</Button>
        {problem && <Outcome role="alert">{problem}</Outcome>}
      </form>
    </>
  );
}

function LinkFields({ version, pages, confidential, settings }: Omit<Props, "path">) {
  const [protection, setProtection] = useState(confidential ? "email" : settings.protected ? "password" : "none");
  const [download, setDownload] = useState(true);
  return (
    <>
      <FormField>
        What visitors can do
        <Select value={download ? "download" : "read"} onChange={(event) => setDownload(event.target.value === "download")}>
          <option value="download">Read and download it</option>
          <option value="read" disabled={!pages}>Only read it in the browser</option>
        </Select>
      </FormField>
      <Checkbox name="can_download" checked={download} readOnly hidden />
      {!pages && <Hint>Only PDF files and pictures can be shown without a download.</Hint>}
      {!download && <Hint>They see the pages as pictures. Across each page stands their email address, or a code that you find in the list of visits.</Hint>}
      <FormField>
        Who can open it
        <Select value={protection} onChange={(event) => setProtection(event.target.value)}>
          {!confidential && !settings.protected && <option value="none">Everyone who has the link</option>}
          {!confidential && <option value="password">With the link and a password</option>}
          <option value="email">Only certain people, with a code by email</option>
        </Select>
      </FormField>
      {confidential && <Hint>The document is confidential, so the link needs the email addresses of the people.</Hint>}
      {protection === "password" && (
        <FormField>
          Password, at least 8 characters
          <Input name="password" required minLength={8} maxLength={200} autoComplete="off" spellCheck={false} />
        </FormField>
      )}
      {protection === "email" && (
        <FormField>
          Their email addresses, one on each line
          <Textarea name="emails" data-as="lines" rows={3} required autoComplete="off" spellCheck={false} />
        </FormField>
      )}
      <FormField>
        Last day
        <Input type="date" name="expires_at" required defaultValue={dayFromNow(Math.min(14, settings.max_days))} min={dayFromNow(0)} max={dayFromNow(settings.max_days)} suppressHydrationWarning />
      </FormField>
      <FormField>
        How many visitors can open the file (optional)
        <Input type="number" name="max_loads" data-as="number" min={1} max={10000} />
      </FormField>
      <FormField>
        Note for yourself, such as who gets it (optional)
        <Input name="name" maxLength={200} autoComplete="off" />
      </FormField>
      <Check>
        <Checkbox name="newest" /> Always give the newest version, not only version {version}
      </Check>
    </>
  );
}

function Made({ url, password }: { url: string; password: string }) {
  const field = useRef<HTMLInputElement>(null);
  const [copied, setCopied] = useState(false);
  useEffect(() => field.current?.select(), []); // it also takes the focus there
  return (
    <div className={styles.made} role="group" aria-label="The new link">
      <FormField>
        Copy the link now. It is shown only this once.
        <Input ref={field} readOnly value={url} onFocus={(event) => event.target.select()} />
      </FormField>
      <Actions>
        <Button
          type="button"
          onClick={() => {
            field.current?.select();
            navigator.clipboard.writeText(url).then(() => setCopied(true), () => setCopied(false));
          }}
        >
          Copy link
        </Button>
        <span role="status" className="text-sm font-medium text-success">{copied && "Copied."}</span>
      </Actions>
      <p>{password ? "Send it yourself, and tell them the password in another way, for example by phone." : "Send it yourself. The DMS does not send it."}</p>
    </div>
  );
}
