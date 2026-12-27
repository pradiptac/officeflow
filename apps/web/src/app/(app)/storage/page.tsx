import type { Metadata } from "next";
import { LocalDate } from "@/components/local-date";
import { Hint } from "@/components/ui/field";
import { Empty, Facts, Intro, Outcome } from "@/components/ui/text";
import { Section } from "@/components/ui/section";
import { Item, ItemContent, ItemList } from "@/components/ui/item";
import { Badge } from "@/components/ui/badge";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import { almostFull, size, used } from "@/lib/storage";
import type { Storage } from "@/lib/types";
import { Ring } from "@/components/ui/ring";

export const metadata: Metadata = { title: "Storage" };

const problems = { missing: "Missing in the storage", changed: "Content was changed" };

export default async function StoragePage() {
  const { me, may } = await signedIn();
  if (!may("storage.view")) {
    return (
      <>
        <h1>Storage</h1>
        <Intro>You do not have permission to see the storage. Ask an administrator if you need it.</Intro>
      </>
    );
  }
  const storage = await load<Storage>("/storage");
  if (!storage.connected) {
    return (
      <>
        <h1>Storage</h1>
        <Intro>{me.tenant.name} cannot store files yet. The operator of this system has to set it up.</Intro>
      </>
    );
  }
  return (
    <>
      <h1>Storage</h1>
      <Intro>The space for the files of {me.tenant.name}. The operator of this system can change the limits.</Intro>

      <Section title="Used space" titleId="space">
        <div className="flex items-center gap-5">
          <Ring aria-labelledby="space used" share={used(storage) / Math.max(storage.quota, 1)} full={almostFull(storage)} />
          <p id="used" className="text-2xl font-bold tracking-tight tabular-nums">{size(used(storage))} of {size(storage.quota)}</p>
        </div>
        {almostFull(storage) && <Outcome>The space is almost used up. When it is full, nobody can upload files.</Outcome>}
        <Facts>
          <div><dt>Stored files</dt><dd>{storage.files.toLocaleString("en")} ({size(storage.stored)})</dd></div>
          <div><dt>Uploads in progress</dt><dd>{size(storage.uploading)}</dd></div>
          <div><dt>Locked infected files</dt><dd>{size(storage.locked)}</dd></div>
          <div><dt>Largest file allowed</dt><dd>{size(storage.max_file_size)}</dd></div>
        </Facts>
      </Section>

      <Section title="Daily check">
        <p>{checkResult(storage)}</p>
        {storage.damaged_total > 0 && (
          <>
            <p>Tell the operator of this system about the files below. The original may still be in a backup.</p>
            <ItemList className="mt-3">
              {storage.damaged.map((file) => (
                <Item key={file.file_id}>
                  <ItemContent>
                    {file.name}
                    <small>Uploaded by {file.user}. Found on <LocalDate value={file.found_at} /></small>
                  </ItemContent>
                  <Badge tone="bad">{problems[file.problem]}</Badge>
                </Item>
              ))}
            </ItemList>
            <More shown={storage.damaged.length} total={storage.damaged_total} />
          </>
        )}
      </Section>

      <Section title="Infected files">
        {storage.infected_total === 0 ? (
          <Empty>None. Every upload is checked for malware before it is stored.</Empty>
        ) : (
          <>
            <p>These uploads contain malware. They were not stored, nobody can open them, and they are deleted automatically.</p>
            <ItemList className="mt-3">
              {storage.infected.map((file) => (
                <Item key={file.id}>
                  <ItemContent>
                    {file.name}
                    <small>
                      Uploaded by {file.user} on <LocalDate value={file.found_at} />. Will be deleted on <LocalDate value={file.deleted_at} />
                    </small>
                  </ItemContent>
                  <Badge tone="bad">{file.malware}</Badge>
                </Item>
              ))}
            </ItemList>
            <More shown={storage.infected.length} total={storage.infected_total} />
          </>
        )}
      </Section>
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
  return total > shown ? <Hint className="mt-4">The newest {shown} of {total} are shown.</Hint> : null;
}
