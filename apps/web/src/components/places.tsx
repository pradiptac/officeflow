"use client";

import Link from "next/link";
import { useState } from "react";
import { listPath, ownFolders } from "@/lib/documents";
import styles from "./ui.module.css";
import { Button } from "./ui/button";

type Place = { id: string; name: string; depth: number };

/** Where documents can be. On a narrow screen it opens on demand. */
export function Places({ departments, current, over }: { departments: Place[]; current: string; over: boolean }) {
  const [open, setOpen] = useState(false);
  const item = (id: string, name: string, depth = 0) => (
    <li key={id} data-depth={Math.min(depth, 5)}>
      <Link href={listPath({ place: id })} aria-current={id === current ? "page" : undefined} onClick={() => setOpen(false)}>{name}</Link>
    </li>
  );
  return (
    <nav aria-label="Places" className={styles.places}>
      <Button type="button" variant="outline" className="min-[52rem]:hidden" aria-expanded={open} onClick={() => setOpen(!open)}>Choose a place</Button>
      <div data-open={open || undefined}>
        <ul>
          {item("", "All documents")}
          {item("mine", "My documents")}
          {item(ownFolders, "My folders")}
          {item("shared", "Shared with me")}
          {item("given", "Shared by me")}
          {item("outside", "Shared by link")}
          {item("archive", "Archive")}
          {over && item("ending", "Period ends soon")}
          {over && item("over", "Period over")}
          {item("trash", "Trash")}
        </ul>
        {departments.length > 0 && (
          <>
            <h2>Departments</h2>
            <ul>{departments.map((d) => item(d.id, d.name, d.depth))}</ul>
          </>
        )}
      </div>
    </nav>
  );
}
