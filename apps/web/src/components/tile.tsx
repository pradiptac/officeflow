"use client";

import Link from "next/link";
import type { ReactNode } from "react";

/** A large link with a light below the pointer. */
export function Tile({ href, icon, title, children }: { href: string; icon: ReactNode; title: string; children: ReactNode }) {
  return (
    <Link
      href={href}
      onPointerMove={(event) => {
        const { left, top } = event.currentTarget.getBoundingClientRect();
        event.currentTarget.style.setProperty("--x", `${event.clientX - left}px`);
        event.currentTarget.style.setProperty("--y", `${event.clientY - top}px`);
      }}
      className="group relative flex items-center gap-3 sm:items-start overflow-hidden rounded-xl bg-card p-3 text-sm sm:p-4 text-foreground no-underline shadow-xs transition-colors before:absolute before:inset-0 before:bg-[radial-gradient(9rem_circle_at_var(--x,50%)_var(--y,0%),color-mix(in_oklab,var(--primary)_55%,transparent),transparent)] before:opacity-0 before:transition-opacity hover:before:opacity-100"
    >
      <span aria-hidden className="relative grid size-9 shrink-0 place-items-center rounded-full bg-accent text-accent-foreground transition-colors group-hover:bg-primary group-hover:text-primary-foreground [&_svg]:size-4.5">{icon}</span>
      <span className="relative min-w-0">
        <strong className="block font-semibold">{title}</strong>
        <span className="block text-[0.8125rem] text-muted-foreground max-sm:hidden">{children}</span>
      </span>
    </Link>
  );
}
