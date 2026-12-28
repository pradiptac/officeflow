"use client";

import { useRouter } from "next/navigation";
import { useEffect, useRef, useState, useTransition, type ReactNode } from "react";
import { chosenName, foldersPath, ownFolders, placeOf } from "@/lib/documents";
import { call } from "@/lib/form";
import { inTreeOrder, type Node } from "@/lib/tree";
import type { Document, Folder, Folders } from "@/lib/types";
import { ChooseAll } from "./choose-all";
import { Button } from "./ui/button";
import { FormField, Hint, Select, inline, stacked } from "./ui/field";
import { Outcome } from "./ui/text";

type Place = { id: string; path: string };

/** The folders of a place in the order of their tree, or null until they are loaded. */
function useFolders(place: string): Node<Folder>[] | null {
  const [found, setFound] = useState<{ place: string; folders: Node<Folder>[] }>();
  useEffect(() => {
    let gone = false;
    void call<Folders>("GET", foldersPath(place)).then(({ data }) => {
      if (!gone) {
        setFound({ place, folders: inTreeOrder(data?.folders ?? []) });
      }
    });
    return () => {
      gone = true;
    };
  }, [place]);
  return found?.place === place ? found.folders : null;
}

type FolderSelectProps = { place: string; value: string; none: string; onChange: (folder: string) => void };

/** Chooses one folder of a place. It is not there if the place has none. */
export function FolderSelect({ place, value, none, onChange }: FolderSelectProps) {
  const folders = useFolders(place);
  if (folders?.length === 0 && !value) {
    return null;
  }
  return (
    <FormField>
      Folder
      <Select value={value} aria-busy={folders === null} onChange={(event) => onChange(event.target.value)}>
        <option value="">{none}</option>
        {value && !folders?.some((f) => f.id === value) && <option value={value}>{folders ? "One that is not here any more" : "Loading"}</option>}
        {folders?.map((f) => <option key={f.id} value={f.id}>{f.path}</option>)}
      </Select>
    </FormField>
  );
}

type Movable = Pick<Document, "id" | "title" | "department" | "folder">;
type Moved = { moved: string[]; refused: { id: string; code: string; message: string }[] };

type MoveProps = { documents: Movable[]; places: Place[]; children?: ReactNode };

/** Moves documents to a folder. With children, which are a list with checkboxes, those that are chosen there. */
export function MoveDocuments({ documents, places, children }: MoveProps) {
  const router = useRouter();
  const list = children !== undefined;
  const form = useRef<HTMLFormElement>(null);
  const status = useRef<HTMLParagraphElement>(null);
  const [chosen, setChosen] = useState<string[]>([]);
  const [chosenPlace, setPlace] = useState<string>(); // the one of the first document until somebody chooses another
  const [folder, setFolder] = useState(list ? "" : (documents[0]?.folder?.id ?? ""));
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(null);
  const [sending, setSending] = useState(false);
  const [refreshing, startRefresh] = useTransition();
  const busy = sending || refreshing;
  const moving = list ? documents.filter((d) => chosen.includes(d.id)) : documents;
  const place = chosenPlace ?? placeOf(moving[0]?.department?.id);
  const folders = useFolders(place);
  const elsewhere = moving.filter((d) => placeOf(d.department?.id) !== place).length;

  const them = !list || elsewhere === 1 ? "it" : "them";

  function read() {
    if (form.current) {
      setChosen(new FormData(form.current).getAll(chosenName).map(String));
      setResult(null);
    }
  }

  async function onSubmit(event: React.SyntheticEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || moving.length === 0) {
      return;
    }
    setSending(true);
    setResult(null);
    const { data, problem } = await call<Moved>("POST", "/documents/move", { document_ids: moving.map((d) => d.id), folder_id: folder || null });
    setSending(false);
    if (!data) {
      setResult({ ok: false, text: problem });
      return;
    }
    const refused = data.refused.map(({ id, message }) => `${documents.find((d) => d.id === id)?.title ?? "A document"}: ${message}`);
    setResult({ ok: refused.length === 0, text: [list ? `${data.moved.length} moved.` : data.moved.length > 0 ? "Moved." : "", ...refused].filter(Boolean).join(" ") });
    for (const box of form.current?.querySelectorAll<HTMLInputElement>("input[type=checkbox]") ?? []) {
      box.checked = false;
    }
    setChosen([]);
    if (list) {
      status.current?.focus(); // the button is gone
    }
    startRefresh(() => router.refresh());
  }

  const target = (
    <>
      <FormField>
        To
        <Select value={place} onChange={(event) => { setPlace(event.target.value); setFolder(""); }}>
          <option value={ownFolders}>My folders</option>
          {places.map((p) => <option key={p.id} value={p.id}>{p.path}</option>)}
        </Select>
      </FormField>
      <FormField>
        Folder
        <Select value={folder} required={elsewhere > 0} aria-busy={folders === null} onChange={(event) => setFolder(event.target.value)}>
          <option value="">{elsewhere > 0 ? "Choose a folder" : "Not in a folder"}</option>
          {folder && folders === null && <option value={folder}>Loading</option>}
          {folders?.map((f) => <option key={f.id} value={f.id}>{f.path}</option>)}
        </Select>
      </FormField>
    </>
  );
  const about = (
    <>
      {folders?.length === 0 && <Hint className="basis-full">There are no folders here yet.</Hint>}
      {elsewhere > 0 && (
        <Hint className="basis-full">
          {list ? (elsewhere === 1 ? "1 of them changes" : `${elsewhere} of them change`) : "It changes"} the department{place === ownFolders ? `: people of the old one may not see ${them} any more.` : `. Other people can then see ${them}, and you may lose your access.`}
        </Hint>
      )}
    </>
  );
  const button = <Button aria-disabled={busy}>{list ? `Move ${moving.length} ${moving.length === 1 ? "document" : "documents"}` : "Move"}</Button>;
  if (!list) {
    return (
      <form onSubmit={onSubmit} className={stacked}>
        {target}
        {about}
        {button}
        <Outcome role="status" ok={result?.ok ?? true}>{result?.text}</Outcome>
      </form>
    );
  }
  return (
    <form ref={form} onSubmit={onSubmit} onChange={(event) => (event.target as HTMLElement).matches("input[type=checkbox]") && read()} aria-label="Documents">
      <p ref={status} role="status" tabIndex={-1} className={`text-sm font-medium outline-none empty:hidden ${result?.ok === false ? "text-destructive" : ""}`}>{result?.text}</p>
      {documents.length > 1 && <div className="mt-3 mb-1 px-4 sm:px-5"><ChooseAll name={chosenName} label="Choose all on this page" /></div>}
      {children}
      {moving.length > 0 && (
        <div role="group" aria-label="Move" className={`${inline} sticky bottom-3 mt-4 rounded-xl border bg-card p-4 shadow-md`}>
          {target}
          {button}
          {about}
        </div>
      )}
    </form>
  );
}
