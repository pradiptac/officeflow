import Link from "next/link";
import { Entrance } from "@/components/entrance";
import { Intro } from "@/components/ui/text";

export default function NotFound() {
  return (
    <Entrance>
      <h1 className="text-3xl">Page not found</h1>
      <Intro className="text-base">The address may be wrong, or the page was removed. <Link href="/">Go to the start page</Link></Intro>
    </Entrance>
  );
}
