import { redirect } from "next/navigation";
import { Shell } from "@/components/shell";
import { currentSession } from "@/lib/session";

export default async function AdminLayout({ children }: { children: React.ReactNode }) {
  const session = await currentSession();
  if (session.state !== "signed-in") {
    redirect("/"); // explains what is wrong
  }
  return <Shell me={session.me}>{children}</Shell>;
}
