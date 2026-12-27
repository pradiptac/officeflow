"use client";

import { useEffect, useId, useState } from "react";
import { call } from "@/lib/form";
import { tagColour } from "@/lib/tag-colour";
import type { Named } from "@/lib/types";
import styles from "./ui.module.css";
import { FormFieldBox, Hint, Input } from "./ui/field";
import { Button } from "./ui/button";

type Props = {
  label?: string;
  tags: Named[];
  onChange: (tags: Named[]) => void;
  department?: string; // of the document
  template?: string;
  text?: string; // words of it are suggested, for example the title
};

/** Adds and removes tags. Without typing it suggests what fits the template and the text. */
export function TagField({ label = "Tags", tags, onChange, department = "", template = "", text = "" }: Props) {
  const id = useId();
  const [typed, setTyped] = useState("");
  const [found, setFound] = useState<{ typed: string; tags: Named[] }>({ typed: "", tags: [] });
  const open = found.tags.filter((t) => !tags.some((chosen) => chosen.id === t.id));

  useEffect(() => {
    let gone = false;
    const timer = setTimeout(async () => {
      const query = new URLSearchParams(Object.entries({ q: typed.trim(), department, template, text: text.slice(0, 500) }).filter(([, value]) => value));
      const { data } = await call<{ tags: Named[] }>("GET", `/tags/suggestions?${query}`);
      if (data && !gone) {
        setFound({ typed: typed.trim(), tags: data.tags });
      }
    }, 200);
    return () => {
      gone = true;
      clearTimeout(timer);
    };
  }, [typed, department, template, text]);

  function add(tag: Named) {
    onChange([...tags, tag]);
    setTyped("");
  }

  return (
    <FormFieldBox role="group" aria-label={label}>
      <label htmlFor={id}>{label} (optional)</label>
      {tags.length > 0 && (
        <ul className={styles.tags}>
          {tags.map((t) => (
            <li key={t.id} data-colour={tagColour(t.id)}>
              {t.name}
              <button type="button" aria-label={`Remove the tag ${t.name}`} onClick={() => onChange(tags.filter((other) => other.id !== t.id))}>×</button>
            </li>
          ))}
        </ul>
      )}
      <Input
        id={id}
        value={typed}
        autoComplete="off"
        placeholder="Type a word"
        onChange={(event) => setTyped(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === "Enter" && typed.trim()) {
            event.preventDefault(); // do not send the form
            if (open[0] && found.typed === typed.trim()) {
              add(open[0]);
            }
          }
        }}
      />
      {open.length > 0 && (
        <span className={styles.offers}>
          {found.typed ? "Found:" : "Suggested:"}
          {open.map((t) => <Button key={t.id} type="button" variant="dashed" size="sm" aria-label={`Add the tag ${t.name}`} onClick={() => add(t)}>{t.name}</Button>)}
        </span>
      )}
      <Hint as="span" role="status">{found.typed && found.typed === typed.trim() && open.length === 0 && `There is no other tag for “${found.typed}” that you can add here.`}</Hint>
    </FormFieldBox>
  );
}
