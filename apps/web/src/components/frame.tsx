import { Bell, Menu } from "lucide-react";
import Link from "next/link";
import type { ReactNode } from "react";
import { theme } from "@/lib/theme";
import { CloseMenus, NavLinks } from "./nav-links";
import type { NavGroup } from "./navigation";
import { SearchBox } from "./search-box";
import { ThemeChoice } from "./theme-choice";
import { Avatar } from "./ui/avatar";
import { Button, buttonVariants } from "./ui/button";

type Props = {
  name: string; // of the organization, or of what this is
  about: string;
  person: { name: string; email: string };
  nav: NavGroup[];
  unread?: number; // without it there are no messages and no search
  children: ReactNode;
};

/** The frame around every page of somebody who is signed in: where to go on the left, who it is on the top right. */
export async function Frame({ name, about, person, nav, unread, children }: Props) {
  const who = person.name || person.email;
  return (
    <div className="lg:pl-60">
      <a href="#content" className="sr-only focus:not-sr-only focus:fixed focus:top-3 focus:left-3 focus:z-50 focus:rounded-md focus:bg-card focus:px-4 focus:py-2 focus:shadow-lg">Skip to content</a>

      {/* On a wide screen it is always there. On a narrow one the button in the header opens it. */}
      <div
        id="menu"
        popover="auto"
        className="fixed inset-y-0 left-0 m-0 h-dvh max-h-none w-60 max-w-[85vw] flex-col overflow-y-auto border-0 border-r bg-sidebar p-0 text-foreground backdrop:bg-black/50 open:flex lg:flex"
      >
        <div className="flex h-14 shrink-0 items-center gap-2.5 px-4">
          <span aria-hidden className="grid size-8 shrink-0 place-items-center rounded-md bg-primary text-sm font-semibold text-primary-foreground">{name.charAt(0).toUpperCase()}</span>
          <p className="min-w-0 leading-tight">
            <strong className="block truncate text-sm font-semibold" title={name}>{name}</strong>
            <small className="block truncate text-xs text-muted-foreground">{about}</small>
          </p>
        </div>
        <NavLinks groups={nav} />
      </div>
      <CloseMenus />

      <header className="sticky top-0 z-20 flex h-14 items-center gap-2 border-b bg-background/90 px-4 backdrop-blur-sm sm:gap-3 sm:px-6">
        <Button type="button" variant="ghost" size="icon" className="-ml-2 lg:hidden" popoverTarget="menu" aria-label="Menu"><Menu aria-hidden /></Button>
        <div className="flex min-w-0 flex-1 items-center">{unread !== undefined && <SearchBox />}</div>
        {unread !== undefined && (
          <Link href="/messages" className={buttonVariants({ variant: "ghost" })}>
            <Bell aria-hidden /><span className="max-sm:sr-only">Messages</span>
            {unread > 0 && <> <span className="rounded-full bg-primary px-1.5 text-xs leading-5 font-semibold text-primary-foreground tabular-nums">{unread > 99 ? "99+" : unread}<span className="sr-only"> new</span></span></>}
          </Link>
        )}
        <Button type="button" variant="ghost" className="px-1.5 sm:pr-3" popoverTarget="account" aria-label={`Account of ${who}`}>
          <Avatar name={who} />
          <span aria-hidden className="max-w-40 truncate max-md:hidden">{who}</span>
        </Button>
        <div id="account" popover="auto" className="fixed inset-auto top-13 right-3 m-0 w-64 rounded-xl border bg-popover p-1.5 text-sm text-foreground shadow-lg">
          <p className="px-2.5 py-2 leading-snug wrap-anywhere">
            <strong className="block font-medium">{who}</strong>
            {person.name && <small className="block text-[0.8125rem] text-muted-foreground">{person.email}</small>}
          </p>
          <ThemeChoice now={await theme()} />
          <form action="/api/v1/auth/logout" method="post" className="border-t pt-1.5">
            <Button variant="ghost" className="w-full justify-start px-2.5">Sign out</Button>
          </form>
        </div>
      </header>

      <main id="content" tabIndex={-1} className="mx-auto max-w-6xl px-4 pt-6 pb-16 outline-none sm:px-6 sm:pt-8">{children}</main>
    </div>
  );
}
