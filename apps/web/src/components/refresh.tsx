"use client";

import { useRouter } from "next/navigation";
import { useEffect } from "react";

/** Loads the page again every few seconds while something is going on, unless nobody looks at it. */
export function Refresh({ seconds = 4 }: { seconds?: number }) {
  const router = useRouter();
  useEffect(() => {
    const timer = setInterval(() => document.visibilityState === "visible" && router.refresh(), seconds * 1000);
    return () => clearInterval(timer);
  }, [router, seconds]);
  return null;
}
