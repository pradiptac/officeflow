import type { ReactNode } from "react";
import { tryLoad } from "@/lib/api";
import type { Me } from "@/lib/types";
import { Frame } from "./frame";
import { tenantNavigation } from "./navigation";

/** The frame around every page of a signed-in user. */
export async function Shell({ me, children }: { me: Me; children: ReactNode }) {
  const unread = (await tryLoad<{ unread: number }>("/notifications/count"))?.unread ?? 0;
  return <Frame name={me.tenant.name} about="Corporate DMS" person={me.user} nav={tenantNavigation(me.permissions)} unread={unread}>{children}</Frame>;
}
