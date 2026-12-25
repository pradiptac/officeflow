"use client";

import Form from "next/form";
import { usePathname } from "next/navigation";
import styles from "./ui.module.css";

/** The search in the frame of every page. The search page has its own. */
export function SearchBox() {
  if (usePathname() === "/search") {
    return null;
  }
  return (
    <Form action="/search" role="search" className={styles.finder} aria-label="All documents">
      <input type="search" name="q" maxLength={500} aria-label="Search all documents" placeholder="Search all documents" />
      <button className={styles.quiet} aria-label="Search documents">Search</button>
    </Form>
  );
}
