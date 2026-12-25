import type { Metadata } from "next";
import { Visitor } from "@/components/visitor";

export const metadata: Metadata = { title: "A document for you", referrer: "no-referrer" };

/** For people outside who got a link. No login, and the server never learns the link. */
export default function Link() {
  return (
    <>
      <noscript>This page needs JavaScript to open the document.</noscript>
      <Visitor />
    </>
  );
}
