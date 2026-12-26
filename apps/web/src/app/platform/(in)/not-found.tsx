import Link from "next/link";
import { Intro } from "@/components/ui/text";

export default function NotFound() {
  return (
    <>
      <h1>This does not exist</h1>
      <Intro>The address may be wrong. <Link href="/platform/tenants">All organizations</Link></Intro>
    </>
  );
}
