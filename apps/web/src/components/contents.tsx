"use client";

import { useEffect, useState } from "react";

/** The parts of a long page. The one that is being read is marked. */
export function Contents({ parts }: { parts: { id: string; name: string }[] }) {
  const [here, setHere] = useState<string | null>(null);
  const ids = parts.map((p) => p.id).join(" ");

  useEffect(() => {
    const seen = new Set<string>();
    const watch = new IntersectionObserver((entries) => {
      entries.forEach(({ target, isIntersecting }) => (isIntersecting ? seen.add(target.id) : seen.delete(target.id)));
      setHere(ids.split(" ").find((id) => seen.has(id)) ?? null);
    }, { rootMargin: "-80px 0px -55% 0px" });
    ids.split(" ").forEach((id) => {
      const part = document.getElementById(id);
      if (part) {
        watch.observe(part);
      }
    });
    return () => watch.disconnect();
  }, [ids]);

  return (
    <nav aria-label="On this page" className="border-l text-sm">
      <p className="px-3 pb-1 text-xs font-medium text-muted-foreground">On this page</p>
      {parts.map(({ id, name }) => (
        <a
          key={id}
          href={`#${id}`}
          aria-current={here === id ? "location" : undefined}
          className="-ml-px block border-l-2 border-transparent px-3 py-1 text-muted-foreground no-underline hover:text-foreground aria-[current]:border-primary aria-[current]:font-medium aria-[current]:text-foreground"
        >
          {name}
        </a>
      ))}
    </nav>
  );
}
