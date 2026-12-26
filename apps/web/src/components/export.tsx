"use client";

import { useState } from "react";
import { understand, unknownProblem } from "@/lib/form";
import { Button } from "./ui/button";
import { inline } from "./ui/field";
import { Outcome } from "./ui/text";
import { cn } from "@/lib/cn";

/** Saves something as a table. It arrives completely or not at all. */
export function Export({ path, done }: { path: string; done: string }) {
  const [state, setState] = useState<{ busy?: boolean; problem?: string; done?: string }>({});

  async function save() {
    if (state.busy) {
      return;
    }
    setState({ busy: true });
    try {
      const response = await fetch(`/api/v1${path}`);
      if (!response.ok) {
        setState({ problem: understand(response.status, await response.text()).problem });
        return;
      }
      const link = document.createElement("a");
      link.href = URL.createObjectURL(await response.blob());
      link.download = /filename="([^"]+)"/.exec(response.headers.get("Content-Disposition") ?? "")?.[1] ?? "table.csv";
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 60_000);
      setState({ done });
    } catch {
      setState({ problem: unknownProblem });
    }
  }

  return (
    <div className={cn(inline, "[&+ul]:mt-4")}>
      <Button type="button" variant="outline" aria-disabled={state.busy} onClick={save}>{state.busy ? "Exporting…" : "Export as a table"}</Button>
      <Outcome role="status" ok={!state.problem}>{state.problem ?? state.done}</Outcome>
    </div>
  );
}
