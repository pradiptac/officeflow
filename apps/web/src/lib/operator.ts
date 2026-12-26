import "server-only";
import { headers } from "next/headers";
import { redirect } from "next/navigation";
import { cache } from "react";
import { get } from "./api";
import type { Operator } from "./platform";

/** Who is signed in to the administration of the platform; null: nobody. Asked once per page. */
export const currentOperator = cache(async (): Promise<Operator | null | "unavailable"> => {
  const requested = await headers();
  try {
    const { status, body } = await get("/api/v1/platform/me", requested.get("host") ?? "", requested.get("cookie") ?? "");
    if (status === 200) {
      return JSON.parse(body) as Operator;
    }
    if (status === 401) {
      return null;
    }
    console.error(JSON.stringify({ msg: "unexpected answer from the API", status }));
  } catch (error) {
    console.error(JSON.stringify({ msg: "API is not reachable", error: String(error) }));
  }
  return "unavailable";
});

/** For pages that make no sense otherwise. The API checks every request itself. */
export async function operator(): Promise<Operator> {
  const who = await currentOperator();
  if (who === null || who === "unavailable") {
    redirect("/platform");
  }
  return who;
}
