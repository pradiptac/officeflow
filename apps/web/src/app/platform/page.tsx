import type { Metadata } from "next";
import { redirect } from "next/navigation";
import { currentOperator } from "@/lib/operator";
import { Entrance } from "@/components/entrance";
import { buttonVariants } from "@/components/ui/button";
import { Intro, Notice } from "@/components/ui/text";
import { cn } from "@/lib/cn";

export const metadata: Metadata = { title: "Platform administration" };

const problems = new Map([
  ["expired", "The sign-in took too long or was interrupted. Please try again."],
  ["no_account", "This account may not run the platform."],
  ["unavailable", "Sign-in is not available right now. Please try again in a few minutes."],
]);

type Props = { searchParams: Promise<{ sign_in?: string | string[] }> };

/** The door for the people who run the platform. */
export default async function Platform({ searchParams }: Props) {
  const [operator, { sign_in: reason }] = await Promise.all([currentOperator(), searchParams]);
  if (operator !== null && operator !== "unavailable") {
    redirect("/platform/overview");
  }
  const problem = operator === "unavailable" ? "The administration does not work right now. The organizations are not affected by this. Please try again in a few minutes." : problems.get(String(reason));
  return (
    <Entrance pile about="Platform administration">
      <div>
        <h1 className="text-3xl">Platform administration</h1>
        <Intro className="mt-2 text-base">For the people who run this system. To open your documents, use the address of your organization.</Intro>
      </div>
      {problem && <Notice tone="bad" role="alert">{problem}</Notice>}
      {/* Not a <Link>: the API answers, and it must not be called in advance. */}
      {operator === null && <a className={cn(buttonVariants(), "h-11 w-full text-base sm:w-auto sm:px-8")} href="/api/v1/auth/login">Sign in</a>}
    </Entrance>
  );
}
