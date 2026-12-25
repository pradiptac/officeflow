"use client";

import { useRouter } from "next/navigation";
import { useEffect } from "react";
import { send } from "@/lib/form";

/** Marks the messages about a document as read when somebody has opened it, also from an email. */
export function MarkRead({ document }: { document: string }) {
  const router = useRouter();
  useEffect(() => {
    void send("POST", "/notifications/read", { document_id: document }).then((problem) => {
      if (problem === null) {
        router.refresh(); // the number at the top
      }
    });
  }, [document, router]);
  return null;
}
