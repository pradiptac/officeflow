import type { Metadata, Viewport } from "next";
import { connection } from "next/server";
import "@fontsource-variable/geist";
import { theme } from "@/lib/theme";
import "./globals.css";

export const metadata: Metadata = {
  title: { default: "Corporate DMS", template: "%s · Corporate DMS" },
  description: "Document management for companies",
  robots: { index: false, follow: false },
};

export const viewport: Viewport = { colorScheme: "light dark" };

export default async function RootLayout({ children }: { children: React.ReactNode }) {
  await connection(); // every page needs its own nonce, see proxy.ts
  return (
    <html lang="en" data-theme={await theme()}>
      <body className="font-sans antialiased">{children}</body>
    </html>
  );
}
