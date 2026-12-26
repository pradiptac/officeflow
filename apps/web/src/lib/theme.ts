import "server-only";
import { cookies } from "next/headers";

export type Theme = "light" | "dark" | undefined; // undefined: like the device

/** The colours that somebody has chosen in this browser. */
export async function theme(): Promise<Theme> {
  const value = (await cookies()).get("theme")?.value;
  return value === "light" || value === "dark" ? value : undefined;
}
