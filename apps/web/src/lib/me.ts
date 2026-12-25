import "server-only";
import { redirect } from "next/navigation";
import { currentSession } from "./session";

/** Who is signed in, for pages that make no sense otherwise. */
export async function signedIn() {
  const session = await currentSession();
  if (session.state !== "signed-in") {
    redirect("/");
  }
  const { me } = session;
  // Only decides what is shown. The API checks every request itself.
  return { me, may: (permission: string) => me.permissions.includes(permission) };
}
