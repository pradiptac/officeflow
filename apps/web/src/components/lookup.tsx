"use client";

import { useEffect, useEffectEvent, useId, useRef, useState } from "react";
import { FormFieldBox, Input } from "./ui/field";

export type Choice = { id: string; value: string; name: string };

type Props = {
  label: string;
  name?: string; // of the hidden field that carries the ID
  required?: boolean;
  placeholder: string;
  problem: string; // what to do if the text matches nothing
  hint?: string; // ID of an explanation
  find: (text: string) => Promise<Choice[] | undefined>; // defined outside of components
  onChoose?: (id: string, name: string) => void; // when it changes
};

/**
 * Chooses something from a list that is too long to load. The visible field refuses to be
 * sent while it matches nothing.
 */
export function Lookup({ label, name, required, placeholder, problem, hint, find, onChoose }: Props) {
  const list = useId();
  const [text, setText] = useState("");
  const [choices, setChoices] = useState<Choice[]>([]);
  const wanted = text.trim().toLowerCase();
  const chosen = choices.find((c) => c.value.toLowerCase() === wanted)?.id ?? "";

  useEffect(() => {
    let gone = false;
    const timer = setTimeout(async () => {
      const found = await find(wanted);
      if (found && !gone) {
        setChoices(found);
      }
    }, 200);
    return () => {
      gone = true;
      clearTimeout(timer);
    };
  }, [wanted, find]);

  const told = useRef("");
  const report = useEffectEvent((id: string) => onChoose?.(id, choices.find((c) => c.id === id)?.name ?? ""));
  useEffect(() => {
    if (told.current !== chosen) {
      told.current = chosen;
      report(chosen);
    }
  }, [chosen]);

  return (
    <FormFieldBox>
      {/* The suggestions stay outside of the label, or their names would belong to it. */}
      <label htmlFor={`${list}-text`}>{label}</label>
      <Input
        id={`${list}-text`}
        list={list}
        value={text}
        required={required}
        autoComplete="off"
        placeholder={placeholder}
        aria-describedby={hint}
        ref={(input) => input?.setCustomValidity(text && !chosen ? problem : "")}
        onChange={(event) => setText(event.target.value)}
      />
      <datalist id={list}>
        {choices.map((c) => <option key={c.id} value={c.value}>{c.name}</option>)}
      </datalist>
      {name && <input type="hidden" name={name} value={chosen} />}
    </FormFieldBox>
  );
}
