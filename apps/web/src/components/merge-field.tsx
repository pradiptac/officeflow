"use client";

import { call } from "@/lib/form";
import type { Page, Tag } from "@/lib/types";
import { Lookup } from "./lookup";

/** Chooses the tag that shall stay. */
export const MergeField = () => <Lookup label="Tag that stays" name="into" required find={tags} placeholder="Type its name" problem="Choose a tag from the list." />;

async function tags(text: string) {
  const { data } = await call<Page<"tags", Tag>>("GET", `/tags?limit=20&q=${encodeURIComponent(text)}`);
  return data?.tags.filter((t) => t.can_manage).map((t) => ({ id: t.id, value: t.name, name: t.synonyms.join(", ") }));
}
