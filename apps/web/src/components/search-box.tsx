"use client";

import { Search } from "lucide-react";
import Form from "next/form";
import { usePathname } from "next/navigation";
import { useEffect, useRef } from "react";
import { Button } from "./ui/button";
import { Input } from "./ui/field";

/** The search in the frame of every page, also with Ctrl+K. The search page has its own. */
export function SearchBox() {
  const input = useRef<HTMLInputElement>(null);
  const own = usePathname() === "/search";

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if ((event.ctrlKey || event.metaKey) && !event.altKey && !event.shiftKey && event.key.toLowerCase() === "k" && input.current) {
        event.preventDefault();
        input.current.focus();
        input.current.select();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);

  if (own) {
    return null;
  }
  return (
    <Form action="/search" role="search" className="relative w-full max-w-md" aria-label="All documents">
      <Input ref={input} type="search" name="q" maxLength={500} className="peer pr-11 shadow-none sm:pr-24" aria-label="Search all documents" aria-keyshortcuts="Control+K" placeholder="Search all documents" />
      <kbd aria-hidden className="pointer-events-none absolute top-1/2 right-11 -translate-y-1/2 rounded-sm border bg-muted px-1.5 font-sans text-[0.6875rem] leading-5 text-muted-foreground peer-focus:hidden pointer-coarse:hidden max-sm:hidden">Ctrl K</kbd>
      <Button variant="ghost" className="absolute inset-y-0 right-0 h-auto w-10 px-0 text-muted-foreground has-[>svg]:px-0 pointer-coarse:h-auto" aria-label="Search documents"><Search aria-hidden /></Button>
    </Form>
  );
}
