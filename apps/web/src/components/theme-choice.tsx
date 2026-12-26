"use client";

import { useState } from "react";
import type { Theme } from "@/lib/theme";
import { keepTheme } from "@/lib/theme-choice";

const choices: { value: Theme; label: string }[] = [{ value: undefined, label: "Device" }, { value: "light", label: "Light" }, { value: "dark", label: "Dark" }];

/** Light or dark. */
export function ThemeChoice({ now }: { now: Theme }) {
  const [chosen, setChosen] = useState(now);

  function choose(value: Theme) {
    setChosen(value);
    keepTheme(value);
  }

  return (
    <fieldset className="border-t px-2.5 py-2.5">
      <legend className="float-left mb-1.5 w-full text-xs font-medium text-muted-foreground">Colours</legend>
      <div className="clear-both grid grid-cols-3 gap-0.5 rounded-lg border bg-muted p-[3px]">
        {choices.map(({ value, label }) => (
          <label key={label} className="cursor-pointer rounded-md py-1 text-center text-[0.8125rem] font-medium text-muted-foreground has-checked:bg-card has-checked:text-foreground has-checked:shadow-xs has-focus-visible:outline-2 has-focus-visible:outline-ring">
            <input type="radio" name="theme" className="sr-only" checked={chosen === value} onChange={() => choose(value)} />
            {label}
          </label>
        ))}
      </div>
    </fieldset>
  );
}
