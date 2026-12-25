import type { Metadata } from "next";
import { LocalDate } from "@/components/local-date";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import { almostFull, size, used } from "@/lib/storage";
import type { Storage } from "@/lib/types";

export const metadata: Metadata = { title: "Storage" };

const problems = { missing: "Missing in the storage", changed: "Content was changed" };

export default async function StoragePage() {
  const { me, may } = await signedIn();
  if (!may("storage.view")) {
    return (
      <>
        <h1>Storage</h1>
        <p className={styles.intro}>You do not have permission to see the storage. Ask an administrator if you need it.</p>
      </>
    );
  }
  const storage = await load<Storage>("/storage");
  if (!storage.connected) {
    return (
      <>
        <h1>Storage</h1>
        <p className={styles.intro}>{me.tenant.name} cannot store files yet. The operator of this system has to set it up.</p>
      </>
    );
  }
  return (
    <>
      <h1>Storage</h1>
      <p className={styles.intro}>The space for the files of {me.tenant.name}. The operator of this system can change the limits.</p>

      <section className={styles.section} aria-labelledby="space">
        <h2 id="space">Used space</h2>
        <p id="used" className={styles.figure}>{size(used(storage))} of {size(storage.quota)}</p>
        <progress className={styles.meter} aria-labelledby="space used" max={Math.max(storage.quota, 1)} value={Math.min(used(storage), storage.quota)} data-full={almostFull(storage) || undefined} />
        {almostFull(storage) && <p className={styles.problem}>The space is almost used up. When it is full, nobody can upload files.</p>}
        <dl className={styles.facts}>
          <div><dt>Stored files</dt><dd>{storage.files.toLocaleString("en")} ({size(storage.stored)})</dd></div>
          <div><dt>Uploads in progress</dt><dd>{size(storage.uploading)}</dd></div>
          <div><dt>Locked infected files</dt><dd>{size(storage.locked)}</dd></div>
          <div><dt>Largest file allowed</dt><dd>{size(storage.max_file_size)}</dd></div>
        </dl>
      </section>

      <section className={styles.section}>
        <h2>Daily check</h2>
        <p>{checkResult(storage)}</p>
        {storage.damaged_total > 0 && (
          <>
            <p>Tell the operator of this system about the files below. The original may still be in a backup.</p>
            <ul className={`${styles.list} ${styles.after}`}>
              {storage.damaged.map((file) => (
                <li key={file.file_id} className={styles.row}>
                  <span className={styles.what}>
                    {file.name}
                    <small>Uploaded by {file.user}. Found on <LocalDate value={file.found_at} /></small>
                  </span>
                  <span className={styles.mark} data-tone="bad">{problems[file.problem]}</span>
                </li>
              ))}
            </ul>
            <More shown={storage.damaged.length} total={storage.damaged_total} />
          </>
        )}
      </section>

      <section className={styles.section}>
        <h2>Infected files</h2>
        {storage.infected_total === 0 ? (
          <p className={styles.empty}>None. Every upload is checked for malware before it is stored.</p>
        ) : (
          <>
            <p>These uploads contain malware. They were not stored, nobody can open them, and they are deleted automatically.</p>
            <ul className={`${styles.list} ${styles.after}`}>
              {storage.infected.map((file) => (
                <li key={file.id} className={styles.row}>
                  <span className={styles.what}>
                    {file.name}
                    <small>
                      Uploaded by {file.user} on <LocalDate value={file.found_at} />. Will be deleted on <LocalDate value={file.deleted_at} />
                    </small>
                  </span>
                  <span className={styles.mark} data-tone="bad">{file.malware}</span>
                </li>
              ))}
            </ul>
            <More shown={storage.infected.length} total={storage.infected_total} />
          </>
        )}
      </section>
    </>
  );
}

function checkResult({ check, damaged_total: damaged }: Storage) {
  if (!check) {
    return "The stored files have not been checked yet. The first check starts within a day.";
  }
  const when = <LocalDate value={check.finished_at} />;
  if (!check.complete) {
    return <>The last check on {when} was interrupted. It is repeated every hour until it is complete.</>;
  }
  return damaged > 0
    ? <>The last check was on {when}. {damaged === 1 ? "1 file has" : `${damaged} files have`} a problem.</>
    : <>The last check was on {when}. All files are where they should be.</>;
}

function More({ shown, total }: { shown: number; total: number }) {
  return total > shown ? <p className={styles.empty}>The newest {shown} of {total} are shown.</p> : null;
}
