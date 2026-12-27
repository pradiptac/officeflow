"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useEffect } from "react";
import { icons, type NavGroup } from "./navigation";

/** The open page is the only one with a colour. */
export function NavLinks({ groups }: { groups: NavGroup[] }) {
  const path = usePathname();
  return (
    <nav aria-label="Main" className="flex flex-col gap-5 px-3 pt-2 pb-6 text-sm">
      {groups.map((group) => (
        <div key={group.name ?? ""}>
          {group.name && <p className="px-3 pb-1 text-xs font-medium text-muted-foreground">{group.name}</p>}
          <ul className="space-y-0.5">
            {group.targets.map(({ href, label, icon }) => {
              const Icon = icons[icon];
              const open = path === href || (href !== "/" && path.startsWith(`${href}/`));
              return (
                <li key={href}>
                  <Link
                    href={href}
                    aria-current={open ? "page" : undefined}
                    className="flex items-center gap-2.5 rounded-lg px-3 py-2 font-medium text-muted-foreground no-underline transition-colors hover:bg-foreground/5 hover:text-foreground aria-[current]:bg-primary aria-[current]:font-semibold aria-[current]:text-primary-foreground pointer-coarse:py-2.5"
                  >
                    <Icon aria-hidden className="size-4 shrink-0" />{label}
                  </Link>
                </li>
              );
            })}
          </ul>
        </div>
      ))}
    </nav>
  );
}

/** A menu that opened a page has done its work. */
export function CloseMenus() {
  const path = usePathname();
  useEffect(() => {
    document.querySelectorAll<HTMLElement>("[popover]:popover-open").forEach((menu) => menu.hidePopover());
  }, [path]);
  return null;
}
