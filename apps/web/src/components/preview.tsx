"use client";

import { useState } from "react";
import { previewLimit } from "@/lib/documents";
import { size } from "@/lib/storage";
import type { Version } from "@/lib/types";
import styles from "./ui.module.css";

/** Shows a file inside the page, if a browser can do that safely. */
export function Preview({ path, version }: { path: string; version: Pick<Version, "name" | "size" | "preview"> }) {
  const [wanted, setWanted] = useState(version.size <= previewLimit);
  const [failed, setFailed] = useState(false);
  if (!version.preview) {
    return <p className={styles.blank}>There is no preview for this type of file. Download it to open it.</p>;
  }
  if (failed) {
    return <p className={styles.blank}>The preview cannot be shown. Download the file to open it.</p>;
  }
  if (!wanted) {
    return (
      <div className={styles.blank}>
        <p>This file has {size(version.size)}, so the preview may take a while.</p>
        <button type="button" className={styles.quiet} onClick={() => setWanted(true)}>Show preview</button>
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
