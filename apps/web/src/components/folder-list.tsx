import { Files, FolderClosed } from "lucide-react";
import Link from "next/link";
import { listPath } from "@/lib/documents";
import { branch, inTreeOrder } from "@/lib/tree";
import type { Folder } from "@/lib/types";
import { ApiButton, ApiForm } from "./api-form";
import { FormField, Input, Select } from "./ui/field";
import { Fold } from "./ui/fold";
import { Actions } from "./ui/text";

type Props = {
  place: string; // in the address
  department: string | null;
  folders: Folder[]; // all of this place
  inside: Folder[]; // of the one that is open
  current: Folder | undefined; // the one that is open
  manage: boolean;
};

/** The folders at one place, and what one can do with them. */
export function FolderList({ place, department, folders, inside, current, manage }: Props) {
  const tree = inTreeOrder(folders);
  const own = current ? branch(tree, current.id) : new Set<string>();
  const top = folders.length > 0 && !current && inside.length > 0;
  return (
    <div className="mb-5">
      {inside.length > 0 && (
        <ul aria-label="Folders" className="grid grid-cols-[repeat(auto-fill,minmax(12rem,1fr))] gap-2.5">
          {inside.map((f) => <Tile key={f.id} href={listPath({ place, folder: f.id })} name={f.name} />)}
          {top && <Tile href={listPath({ place, folder: "none" })} name="Not in a folder" loose />}
        </ul>
      )}
      {manage && (
        <div className="mt-2">
          <Fold title={current ? "New folder inside this one" : "New folder"}>
            <ApiForm method="POST" path="/folders" fixed={{ department_id: department, parent_id: current?.id ?? null }} submit="Create folder" done="Created." inline>
              <FormField>
                Name
                <Input name="name" required maxLength={100} autoComplete="off" />
              </FormField>
            </ApiForm>
          </Fold>
          {current && (
            <Fold title="Rename, move or delete this folder">
              <ApiForm key={`${current.id} ${current.name} ${current.parent_id}`} method="PATCH" path={`/folders/${current.id}`} submit="Save folder" done="Saved." keep>
                <FormField>
                  Name
                  <Input name="name" defaultValue={current.name} required maxLength={100} autoComplete="off" />
                </FormField>
                <FormField>
                  Inside
                  <Select name="parent_id" defaultValue={current.parent_id ?? ""}>
                    <option value="">No other folder</option>
                    {tree.filter((f) => !own.has(f.id)).map((f) => <option key={f.id} value={f.id}>{f.path}</option>)}
                  </Select>
                </FormField>
              </ApiForm>
              <Actions>
                <ApiButton
                  method="DELETE"
                  path={`/folders/${current.id}`}
                  label="Delete folder"
                  about={current.name}
                  question={`Delete the folder ${current.name}?`}
                  detail="Only an empty folder can be deleted. No document is lost."
                  goTo={listPath({ place, folder: current.parent_id ?? undefined })}
                />
              </Actions>
            </Fold>
          )}
        </div>
      )}
    </div>
  );
}

function Tile({ href, name, loose }: { href: string; name: string; loose?: boolean }) {
  const Icon = loose ? Files : FolderClosed;
  return (
    <li>
      <Link href={href} className={`flex h-full min-h-12 items-center gap-2.5 rounded-xl px-3.5 py-2.5 text-sm font-medium wrap-anywhere no-underline transition-colors ${loose ? "border border-dashed text-muted-foreground hover:text-foreground" : "bg-card text-foreground shadow-xs hover:bg-accent hover:text-accent-foreground"}`}>
        <Icon aria-hidden className="size-4.5 shrink-0" />
        {name}
      </Link>
    </li>
  );
}
