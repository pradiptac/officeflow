import Link from "next/link";
import { Intro } from "@/components/ui/text";

export default function NotFound() {
  return (
    <>
      <h1>This does not exist</h1>
      <Intro>It may have been deleted, or you do not have access to it any more. <Link href="/">Go to the start page</Link></Intro>
    </>
  );
}
