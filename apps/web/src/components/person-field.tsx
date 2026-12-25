"use client";

import { call } from "@/lib/form";
import type { Page, User } from "@/lib/types";
import { Lookup } from "./lookup";

type Props = { label?: string; name?: string; required?: boolean; hint?: string; onChoose?: (id: string, name: string) => void };

/** Chooses a person by name or email address. */
export function PersonField({ label = "Person", name = "user_id", required = true, hint, onChoose }: Props) {
  return (
    <Lookup label={label} name={onChoose ? undefined : name} required={required} hint={hint} onChoose={onChoose} find={people} placeholder="Type a name or email address" problem="Choose a person from the list." />
  );
}

async function people(text: string) {
  const { data } = await call<Page<"users", User>>("GET", `/users?limit=20&q=${encodeURIComponent(text)}`);
  return data?.users.filter((p) => p.status !== "disabled").map((p) => ({ id: p.id, value: p.email, name: p.name }));
}
