import type { Metadata } from "next";
import { Frame } from "@/components/frame";
import { platformNavigation } from "@/components/navigation";
import { operator } from "@/lib/operator";

export const metadata: Metadata = { title: { default: "Platform administration", template: "%s · Platform administration" } };

/** The frame around every page for operators. */
export default async function PlatformLayout({ children }: { children: React.ReactNode }) {
  return <Frame name="Platform" about="Administration" person={await operator()} nav={platformNavigation}>{children}</Frame>;
}
