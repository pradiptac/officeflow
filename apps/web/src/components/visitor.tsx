"use client";

import { FileText } from "lucide-react";
import { useCallback, useEffect, useState, useSyncExternalStore } from "react";
import { call } from "@/lib/form";
import { size } from "@/lib/storage";
import type { Opened } from "@/lib/types";
import { LocalDate } from "./local-date";
import { Pages } from "./pages";
import { Preview } from "./preview";
import { Actions, Empty, Facts, Intro, Outcome } from "./ui/text";
import { FormField, Input, stacked } from "./ui/field";
import { Button } from "./ui/button";
import { Section } from "./ui/section";

type Reply = { needs: "" | "password" | "email"; organization: string; visit: Opened | null };

const onHash = (changed: () => void) => {
  addEventListener("hashchange", changed);
  return () => removeEventListener("hashchange", changed);
};

/** The page for people without an account. The secret of the link stays in the browser: the part after # is never sent with an address. */
export function Visitor() {
  const token = useSyncExternalStore(onHash, () => location.hash.slice(1), () => null);
  return token === null ? <Frame><Empty>Opening the document…</Empty></Frame> : <Door key={token} token={token} />;
}

function Frame({ organization, children }: { organization?: string; children: React.ReactNode }) {
  return (
    <div className="mx-auto min-h-dvh max-w-3xl px-4 pt-6 pb-16 sm:px-6 sm:pt-10">
      <header className="mb-8 flex items-center gap-2.5 text-sm font-semibold"><span aria-hidden className="grid size-8 place-items-center rounded-lg bg-secondary text-secondary-foreground"><FileText className="size-4" /></span><p className="min-w-0 wrap-anywhere">{organization ?? "Corporate DMS"}</p></header>
      <main id="content">{children}</main>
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
    return <Frame><h1>This document cannot be opened</h1><Intro role="alert">{problem}</Intro></Frame>;
  }
  if (reply === null) {
    return <Frame><Empty>Opening the document…</Empty></Frame>;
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
      className={`${stacked} mt-3`}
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
      <FormField>{label}{children}</FormField>
      <Button aria-disabled={busy}>{submit}</Button>
      <Outcome role="alert">{problem}</Outcome>
    </form>
  );
}

function Password({ open }: { open: Open }) {
  return (
    <>
      <Intro>It is protected with a password. The person who sent you the link knows it.</Intro>
      <Ask label="Password" submit="Open" onAnswer={async (password) => (await open({ password }))?.problem ?? null}>
        <Input type="password" name="value" required autoComplete="off" />
      </Ask>
    </>
  );
}

function Code({ token, open }: { token: string; open: Open }) {
  const [sent, setSent] = useState<{ email: string; challenge: string } | null>(null);
  if (sent === null) {
    return (
      <>
        <Intro>To open it, enter the email address that it was meant for. You get a code there.</Intro>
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
          <Input type="email" name="value" required autoComplete="email" />
        </Ask>
      </>
    );
  }
  return (
    <>
      <Intro role="status">If the document is meant for {sent.email}, a code with six digits is on its way there. It works for ten minutes.</Intro>
      <Ask key="code" label="Code" submit="Open" onAnswer={async (code) => (await open({ challenge: sent.challenge, code }))?.problem ?? null}>
        <Input name="value" required inputMode="numeric" autoComplete="one-time-code" maxLength={10} />
      </Ask>
      <Button type="button" variant="outline" className="mt-4" onClick={() => setSent(null)}>Send another code</Button>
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
      <Intro>
        {visit.from && <>{visit.from} shares this document with you. </>}
        The link works until <LocalDate value={visit.expires_at} />.
        {!visit.can_download && (visit.file.pages ? " You can read it here, but not download it." : " It is only for reading here, but this type of file cannot be shown. Ask the person who sent you the link.")}
      </Intro>
      <Facts>
        <div><dt>File</dt><dd>{visit.file.name}</dd></div>
        <div><dt>Size</dt><dd>{size(visit.file.size)}</dd></div>
        <div><dt>Added</dt><dd><LocalDate value={visit.file.created_at} /></dd></div>
      </Facts>
      <Actions>
        {visit.can_download && <Button type="button" onClick={async () => { if (await still()) { open(`${path}/content`, "_self"); } }}>Download</Button>}
        {!visit.can_download && visit.file.pages && !looking && <Button type="button" onClick={async () => setLooking(await still())}>Read the document</Button>}
        {visit.can_download && visit.file.preview && !looking && <Button type="button" variant="outline" onClick={async () => setLooking(await still())}>Show it here</Button>}
      </Actions>
      {looking && visit.can_download && <Section aria-label="Preview"><Preview path={`${path}/preview`} version={visit.file} /></Section>}
      {looking && !visit.can_download && <Section aria-label="Document"><Pages path={`/external-links/visits/${visit.id}/pages`} name={visit.file.name} onProblem={still} /></Section>}
    </>
  );
}
