"use client";

import { useRouter } from "next/navigation";
import { Fragment, useEffect, useRef, useState, useTransition, type ReactNode } from "react";
import { call, send, toBody } from "@/lib/form";
import { Button } from "./ui/button";
import { Actions, Outcome } from "./ui/text";
import { inline as beside, stacked } from "./ui/field";
import { Dialog } from "./ui/dialog";

type Props = {
  method: "POST" | "PATCH" | "PUT";
  path: string;
  fixed?: Record<string, unknown>; // sent together with the fields
  submit: string;
  done: string; // what to say afterwards
  keep?: boolean; // keep the entered values
  inline?: boolean;
  goTo?: string; // where to continue if this page is gone
  follow?: string; // continue at this address with the ID of what was made
  children: ReactNode;
};

/** If something disappears after its work, the keyboard continues at the content, not at the top of the page. */
function useFocusAfterwards() {
  useEffect(() => () => {
    if (document.activeElement === document.body) {
      document.getElementById("content")?.focus({ preventScroll: true });
    }
  }, []);
}

/** A form whose fields are sent to the API. Afterwards the page shows the new state. */
export function ApiForm({ method, path, fixed, submit, done, keep, inline, goTo, follow, children }: Props) {
  const router = useRouter();
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(null);
  const [round, setRound] = useState(0);
  const [sending, setSending] = useState(false);
  const [refreshing, startRefresh] = useTransition();
  const busy = sending || refreshing;
  useFocusAfterwards();

  async function onSubmit(event: React.SyntheticEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) {
      return;
    }
    const body = { ...toBody(event.currentTarget), ...fixed };
    setSending(true);
    setResult(null);
    const { data, problem } = await call<{ id: string } | null>(method, path, body);
    setSending(false);
    setResult(problem === undefined ? { ok: true, text: done } : { ok: false, text: problem });
    if (problem === undefined) {
      if (!keep) {
        setRound((n) => n + 1);
      }
      startRefresh(() => {
        if (follow && data) {
          router.push(`${follow}/${data.id}`);
          return;
        }
        if (goTo) {
          router.replace(goTo);
        }
        router.refresh();
      });
    }
  }

  return (
    <form onSubmit={onSubmit} className={inline ? beside : stacked}>
      <Fragment key={round}>{children}</Fragment> {/* new fields are empty again */}
      <Button aria-disabled={busy}>{submit}</Button>
      <Outcome role="status" ok={result?.ok ?? true}>{result?.text}</Outcome>
    </form>
  );
}

type ButtonProps = {
  method: "POST" | "DELETE" | "PATCH";
  path: string;
  body?: unknown;
  label: string;
  about: string; // what it acts on, for screen readers
  question?: string; // asked before doing it
  detail?: string;
  goTo?: string; // where to continue if this page is gone
};

/** A button that changes something, after a question if there is one. */
export function ApiButton({ method, path, body, label, about, question, detail, goTo }: ButtonProps) {
  const router = useRouter();
  const dialog = useRef<HTMLDialogElement>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  useFocusAfterwards();

  async function run() {
    if (busy) {
      return;
    }
    setBusy(true);
    const result = await send(method, path, body);
    setBusy(false);
    setProblem(result);
    if (result === null) {
      dialog.current?.close();
      if (goTo) {
        router.replace(goTo);
      }
      router.refresh();
    }
  }

  return (
    <>
      <Button
        type="button"
        variant="outline"
        aria-label={`${label}: ${about}`}
        aria-disabled={busy}
        onClick={() => {
          setProblem(null);
          if (question) {
            dialog.current?.showModal();
            cancel.current?.focus(); // pressing Enter twice must not do it
          } else {
            void run();
          }
        }}
      >
        {label}
      </Button>
      {!question && problem && <span role="alert" className="text-sm font-medium text-destructive">{problem}</span>}
      {question && (
        <Dialog ref={dialog} aria-label={question}>
          <h2>{question}</h2>
          {detail && <p>{detail}</p>}
          {problem && <Outcome role="alert">{problem}</Outcome>}
          <Actions>
            <Button type="button" variant="destructive" aria-disabled={busy} onClick={() => void run()}>{label}</Button>
            <Button ref={cancel} type="button" variant="outline" onClick={() => dialog.current?.close()}>Cancel</Button>
          </Actions>
        </Dialog>
      )}
    </>
  );
}
