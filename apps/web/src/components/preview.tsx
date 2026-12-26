"use client";

import { FileX } from "lucide-react";
import { useState } from "react";
import { previewLimit } from "@/lib/documents";
import { size } from "@/lib/storage";
import type { Version } from "@/lib/types";
import styles from "./ui.module.css";
import { Button } from "./ui/button";
import { Empty, blank } from "./ui/text";
import { cn } from "@/lib/cn";

/** Shows a file inside the page, if a browser can do that safely. */
export function Preview({ path, version }: { path: string; version: Pick<Version, "name" | "size" | "preview"> }) {
  const [wanted, setWanted] = useState(version.size <= previewLimit);
  const [failed, setFailed] = useState(false);
  if (!version.preview) {
    return <Empty icon={FileX} className={blank}>There is no preview for this type of file. Download it to open it.</Empty>;
  }
  if (failed) {
    return <Empty icon={FileX} className={blank}>The preview cannot be shown. Download the file to open it.</Empty>;
  }
  if (!wanted) {
    return (
      <div className={cn(blank, "grid justify-items-center gap-3 px-4 py-8 text-center text-sm text-muted-foreground")}>
        <p>This file has {size(version.size)}, so the preview may take a while.</p>
        <Button type="button" variant="outline" onClick={() => setWanted(true)}>Show preview</Button>
      </div>
    );
  }
  // Chrome and Edge: without the list of pages, as wide as the frame. Others ignore it.
  const view = version.preview === "pdf" ? "#navpanes=0&view=FitH" : "";
  return (
    <>
      {version.preview === "image" ? (
        // eslint-disable-next-line @next/next/no-img-element -- private files must not pass through the image service
        <img className={styles.picture} src={path} alt={`Preview of ${version.name}`} onError={() => setFailed(true)} />
      ) : (
        <iframe className={styles.frame} src={path + view} title={`Preview of ${version.name}`} sandbox={version.preview === "text" ? "" : undefined} />
      )}
      <p><a href={path} target="_blank" rel="noopener">Open the preview in a new tab</a></p>
    </>
  );
}
