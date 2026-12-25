"use client";

import { useEffect, useId, useState } from "react";
import type { Page, User } from "@/lib/types";
import styles from "./ui.module.css";

/**
 * Chooses a person by name or email address. The hidden field carries the ID, and the
 * visible one refuses to be sent while it matches nobody.
 */
export function PersonField({ label = "Person", name = "user_id", required = true }: { label?: string; name?: string; required?: boolean }) {
  const list = useId();
  const [text, setText] = useState("");
  const [people, setPeople] = useState<User[]>([]);
  const chosen = people.find((p) => p.email === text.trim().toLowerCase());

  useEffect(() => {
    const abort = new AbortController();
    const timer = setTimeout(async () => {
      try {
        const response = await fetch(`/api/v1/users?limit=20&q=${encodeURIComponent(text.trim())}`, { signal: abort.signal });
        if (response.ok) {
          setPeople(((await response.json()) as Page<"users", User>).users.filter((p) => p.status !== "disabled"));
        }
      } catch {
        // Typing on starts the next search.
      }
    }, 200);
    return () => {
      clearTimeout(timer);
      abort.abort();
    };
  }, [text]);

  return (
    <div className={styles.field}>
      {/* The suggestions stay outside of the label, or their names would belong to it. */}
      <label htmlFor={`${list}-text`}>{label}</label>
      <input
        id={`${list}-text`}
        list={list}
        value={text}
        required={required}
        autoComplete="off"
        placeholder="Type a name or email address"
        ref={(input) => input?.setCustomValidity(text && !chosen ? "Choose a person from the list." : "")}
        onChange={(event) => setText(event.target.value)}
      />
      <datalist id={list}>
        {people.map((p) => <option key={p.id} value={p.email}>{p.name}</option>)}
      </datalist>
      <input type="hidden" name={name} value={chosen?.id ?? ""} />
    </div>
  );
}
