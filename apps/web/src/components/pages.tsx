"use client";

import { useEffect, useState } from "react";
import { call } from "@/lib/form";
import { missingPages, nextLook } from "@/lib/pages";
import type { FilePages } from "@/lib/types";
import styles from "./ui.module.css";
import { Button } from "./ui/button";
import { blank } from "./ui/text";
import { cn } from "@/lib/cn";

/**
 * Shows the pages of a file as pictures, for people who may read it but not have it. The server
 * draws them when somebody asks for the first time, so they appear one after the other.
 * onProblem learns when the server refuses, and returns whether to go on here.
 */
export function Pages({ path, name, onProblem }: { path: string; name: string; onProblem?: () => Promise<boolean> }) {
  const [round, setRound] = useState(0);
  return <Reader key={round} path={path} name={name} onProblem={onProblem} onAgain={() => setRound((n) => n + 1)} />;
}

function Reader({ path, name, onProblem, onAgain }: Parameters<typeof Pages>[0] & { onAgain: () => void }) {
  const [found, setFound] = useState<FilePages | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const [slow, setSlow] = useState(false);

  useEffect(() => {
    let gone = false;
    let timer: ReturnType<typeof setTimeout>;
    const started = Date.now();
    const look = async (times: number) => {
      const answer = await call<FilePages>("GET", path);
      if (gone) {
        return;
      }
      if (answer.problem !== undefined) {
        setProblem(answer.problem);
        return;
      }
      setFound(answer.data);
      if (answer.data.state === "waiting") {
        setSlow(Date.now() - started > 30_000);
        timer = setTimeout(() => void look(times + 1), nextLook(times));
      }
    };
    void look(0);
    return () => {
      gone = true;
      clearTimeout(timer);
    };
  }, [path]);

  const again = async () => {
    if (!onProblem || (await onProblem())) {
      onAgain();
    }
  };
  if (problem !== null) {
    return (
      <div className={cn(blank, "grid justify-items-center gap-3 px-4 py-8 text-center text-sm text-muted-foreground")}>
        <p role="alert">{problem}</p>
        <Button type="button" variant="outline" onClick={again}>Try again</Button>
      </div>
    );
  }
  const waiting = found === null || found.state === "waiting";
  const missing = found && missingPages(found);
  const ready = found?.ready ?? 0;
  return (
    <>
      {ready > 0 && (
        // A frame that scrolls must be reachable with the keyboard.
        <div className={styles.pages} role="region" aria-label={`Pages of ${name}`} tabIndex={0}>
          {Array.from({ length: ready }, (_, i) => <PagePicture key={i} src={`/api/v1${path}/${i + 1}`} label={found?.pages ? `Page ${i + 1} of ${found.pages}` : `Page ${i + 1}`} onAgain={again} />)}
        </div>
      )}
      <p role="status" className={waiting || missing ? cn("text-sm text-muted-foreground", ready === 0 && [blank, "px-4 py-8 text-center"]) : undefined}>
        {waiting ? (ready > 0 ? "More pages are being prepared…" : slow ? "Preparing the pages takes longer than usual. You can leave this page open or come back later." : "Preparing the pages…") : missing}
      </p>
    </>
  );
}

function PagePicture({ src, label, onAgain }: { src: string; label: string; onAgain: () => void }) {
  const [failed, setFailed] = useState(false);
  if (failed) {
    return (
      <div className={cn(blank, "grid justify-items-center gap-3 px-4 py-8 text-center text-sm text-muted-foreground")}>
        <p>{label} could not be loaded.</p>
        <Button type="button" variant="outline" onClick={onAgain}>Try again</Button>
      </div>
    );
  }
  return (
    <figure>
      {/* eslint-disable-next-line @next/next/no-img-element -- private files must not pass through the image service */}
      <img src={src} alt={label} loading="lazy" draggable={false} onError={() => setFailed(true)} />
      <figcaption>{label}</figcaption>
    </figure>
  );
}
