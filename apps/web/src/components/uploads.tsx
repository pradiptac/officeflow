"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import { carry, defaults, toValues, type Inputs } from "@/lib/fields";
import { size } from "@/lib/storage";
import type { Named, Template } from "@/lib/types";
import { follow, sendFile, type Progress, type Target } from "@/lib/upload";
import { FieldInputs, type Places } from "./field-inputs";
import { TagField } from "./tag-field";
import styles from "./ui.module.css";

type Item = { id: number; file: File; key: string; target: Target; progress: Progress };

const atOnce = 3; // the rest waits, so that the first files are not slow

/** Sends files in the background of a page and knows how far each one is. */
export function useUploads(done?: () => void) {
  const [items, setItems] = useState<Item[]>([]);
  const queue = useRef<Item[]>([]);
  const sending = useRef(0);
  const count = useRef(0);
  const gone = useRef(false);
  const busy = items.some(({ progress }) => progress.state === "waiting" || progress.state === "sending");

  useEffect(() => {
    gone.current = false;
    return () => {
      gone.current = true;
    };
  }, []);

  // Leaving now would interrupt the transfer.
  useEffect(() => {
    if (!busy) {
      return;
    }
    const ask = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener("beforeunload", ask);
    return () => window.removeEventListener("beforeunload", ask);
  }, [busy]);

  const report = (id: number) => (progress: Progress) => setItems((all) => all.map((item) => (item.id === id ? { ...item, progress } : item)));

  async function work() {
    if (sending.current >= atOnce) {
      return;
    }
    const item = queue.current.shift();
    if (!item) {
      return;
    }
    sending.current++;
    const upload = await sendFile(item.file, item.key, item.target, report(item.id));
    sending.current--;
    void work();
    if (upload) {
      await follow(upload, (progress) => {
        report(item.id)(progress);
        if (progress.state === "done") {
          done?.();
        }
      }, () => gone.current);
    }
  }

  function start(more: Item[]) {
    queue.current.push(...more);
    more.forEach(() => void work());
  }

  function add(files: File[], target: Target) {
    const more = files.map((file): Item => ({ id: ++count.current, file, key: crypto.randomUUID(), target, progress: { state: "waiting" } }));
    setItems((all) => [...all, ...more]);
    start(more);
  }

  function again(item: Item) {
    report(item.id)({ state: "waiting" });
    start([item]);
  }

  return { items, add, again, busy };
}

export function UploadList({ items, again }: { items: Item[]; again: (item: Item) => void }) {
  if (items.length === 0) {
    return null;
  }
  const count = (state: Progress["state"]) => items.filter(({ progress }) => progress.state === state).length;
  const [finished, failed, arrived] = [count("done"), count("failed"), count("checking")];
  const all = finished + failed + arrived === items.length;
  return (
    <section className={styles.section} aria-labelledby="progress">
      <h2 id="progress">Progress</h2>
      <p role="status">
        {finished} of {items.length} finished{failed > 0 && `, ${failed} not accepted`}.{" "}
        {!all ? "Keep this page open until everything is sent." : arrived > 0 && "Everything is sent. You can leave this page now."}
      </p>
      <ul className={`${styles.list} ${styles.after}`}>
        {items.map((item) => (
          <li key={item.id} className={styles.row}>
            <span className={styles.what}>
              {item.progress.state === "done" ? <Link href={`/documents/${item.progress.document.id}`}>{item.file.name}</Link> : item.file.name}
              <State item={item} />
            </span>
            {item.progress.state === "failed" && item.progress.again && (
              <button type="button" className={styles.quiet} aria-label={`Try again: ${item.file.name}`} onClick={() => again(item)}>Try again</button>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}

function State({ item: { file, progress } }: { item: Item }) {
  switch (progress.state) {
    case "waiting":
      return <small>Waiting, {size(file.size)}</small>;
    case "sending":
      return (
        <>
          <progress className={styles.meter} aria-label={`Sending ${file.name}`} value={progress.part} />
          <small>{Math.floor(progress.part * 100)}% of {size(file.size)} sent</small>
        </>
      );
    case "checking":
      return <small>Sent. It is being checked for malware.</small>;
    case "done":
      return <small>{progress.document.number}</small>;
    case "failed":
      return <small className={styles.problem}>{progress.problem}</small>;
  }
}

type FormProps = { departments: { id: string; path: string }[]; selected: string; templates: Template[]; places: Places };

/** Makes documents of files. */
export function UploadForm({ departments, selected, templates, places }: FormProps) {
  const { items, add, again } = useUploads();
  const [files, setFiles] = useState<File[]>([]);
  const [department, setDepartment] = useState(selected);
  const [over, setOver] = useState(false);
  const [template, setTemplate] = useState<Template>();
  const [inputs, setInputs] = useState<Inputs>({});
  const [tags, setTags] = useState<Named[]>([]);
  const [sent, setSent] = useState<number | null>(null); // where the last files begin in items
  const kind = template?.definition;
  const input = useRef<HTMLInputElement>(null);

  function chooseTemplate(id: string) {
    const next = templates.find((t) => t.id === id);
    setInputs(carry(kind?.fields ?? [], next?.definition?.fields ?? [], inputs));
    setTemplate(next);
  }

  /** The next files are other documents. What was entered only stays if it was refused. */
  function chooseFiles(chosen: File[]) {
    setFiles(chosen);
    if (sent !== null && !items.slice(sent).some(({ progress }) => progress.state === "failed")) {
      setInputs(defaults(kind?.fields ?? []));
      setTags([]);
    }
    setSent(null);
  }

  function onSubmit(event: React.SyntheticEvent<HTMLFormElement>) {
    event.preventDefault();
    const fields = new FormData(event.currentTarget);
    add(files, {
      path: "/documents",
      body: {
        title: String(fields.get("title") ?? "").trim(),
        department_id: department || null,
        classification: fields.get("classification") ?? kind?.classification ?? "internal",
        tags: tags.map((t) => t.id),
        ...(template && { template_id: template.id, fields: toValues(kind?.fields ?? [], inputs) }),
      },
    });
    setSent(items.length);
    setFiles([]);
    if (input.current) {
      input.current.value = "";
      input.current.focus();
    }
  }

  function onDrop(event: React.DragEvent) {
    event.preventDefault();
    setOver(false);
    if (input.current && event.dataTransfer.files.length > 0) {
      input.current.files = event.dataTransfer.files;
      chooseFiles([...event.dataTransfer.files]);
    }
  }

  return (
    <>
      <form onSubmit={onSubmit} className={`${styles.form} ${styles.section}`}>
        <div className={styles.drop} data-over={over || undefined} onDragOver={(event) => { event.preventDefault(); setOver(true); }} onDragLeave={() => setOver(false)} onDrop={onDrop}>
          <label className={styles.field}>
            Files
            <input ref={input} type="file" multiple required onChange={(event) => chooseFiles([...(event.target.files ?? [])])} />
          </label>
          <p>Or drop them here.</p>
        </div>
        {files.length === 1 && files[0] && (
          <label className={styles.field}>
            Title
            <input key={files[0].name} name="title" defaultValue={files[0].name.replace(/(.)\.[^.]*$/, "$1")} maxLength={500} autoComplete="off" />
          </label>
        )}
        <label className={styles.field}>
          Department
          <select value={department} onChange={(event) => setDepartment(event.target.value)}>
            <option value="">None, these are my own documents</option>
            {departments.map((d) => <option key={d.id} value={d.id}>{d.path}</option>)}
          </select>
        </label>
        {department ? (
          <fieldset key={template?.id} className={styles.choices}>
            <legend>Who can see them</legend>
            <label className={styles.check}><input type="radio" name="classification" value="internal" defaultChecked={kind?.classification !== "confidential"} /> Everyone in the department</label>
            <label className={styles.check}><input type="radio" name="classification" value="confidential" defaultChecked={kind?.classification === "confidential"} /> Confidential: only you, the managers, and people with a role for it</label>
          </fieldset>
        ) : (
          <p className={styles.intro}>Only you see them, and people whose role covers the whole organization, such as administrators.</p>
        )}
        {templates.length > 0 && (
          <label className={styles.field}>
            Template
            <select value={template?.id ?? ""} onChange={(event) => chooseTemplate(event.target.value)}>
              <option value="">None</option>
              {templates.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
            </select>
            {kind?.description && <small className={styles.hint}>{kind.description}</small>}
          </label>
        )}
        {kind && <FieldInputs key={`${template?.id} ${sent === null}`} fields={kind.fields} inputs={inputs} onChange={(key, input) => setInputs((all) => ({ ...all, [key]: input }))} {...places} />}
        <TagField tags={tags} onChange={setTags} department={department} template={template?.id} text={files.map((f) => f.name).join(" ")} />
        {files.length > 1 && <p>These choices count for all {files.length} files.</p>}
        <button className={styles.primary}>Upload</button>
      </form>
      <UploadList items={items} again={again} />
    </>
  );
}

/** Adds a new version to a document. */
export function VersionForm({ document }: { document: string }) {
  const router = useRouter();
  const { items, add, again, busy } = useUploads(() => router.refresh());

  function onSubmit(event: React.SyntheticEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const fields = new FormData(form);
    const file = fields.get("file");
    if (busy || !(file instanceof File)) {
      return;
    }
    add([file], { path: `/documents/${document}/versions`, body: { comment: String(fields.get("comment") ?? "").trim() } });
    form.reset();
  }

  return (
    <>
      <form onSubmit={onSubmit} className={styles.form}>
        <label className={styles.field}>
          File
          <input type="file" name="file" required />
        </label>
        <label className={styles.field}>
          What has changed (optional)
          <textarea name="comment" rows={2} maxLength={1000} />
        </label>
        <button className={styles.primary} aria-disabled={busy}>Add version</button>
      </form>
      <UploadList items={items} again={again} />
    </>
  );
}
