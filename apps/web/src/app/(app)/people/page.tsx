import type { Metadata } from "next";
import Link from "next/link";
import { ApiButton, ApiForm } from "@/components/api-form";
import { Empty, Intro, Next } from "@/components/ui/text";
import { Section } from "@/components/ui/section";
import { FormField, Input, inline } from "@/components/ui/field";
import { Button } from "@/components/ui/button";
import { Item, ItemContent, ItemList } from "@/components/ui/item";
import { Avatar } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import type { Page, User } from "@/lib/types";

export const metadata: Metadata = { title: "People" };

type Props = { searchParams: Promise<{ q?: string | string[]; cursor?: string | string[] }> };

export default async function People({ searchParams }: Props) {
  const params = await searchParams;
  const query = new URLSearchParams({ q: String(params.q ?? ""), cursor: String(params.cursor ?? "") });
  const [{ me, may }, { users, next_cursor }] = await Promise.all([signedIn(), load<Page<"users", User>>(`/users?${query}`)]);
  const q = query.get("q") ?? "";
  const manage = may("users.manage");
  const places = manage ? await load<{ people: number; most_people: number | null }>("/users/count") : null;
  return (
    <>
      <h1>People</h1>
      <Intro>Everyone with an account at {me.tenant.name}.</Intro>

      {manage && (
        <Section title="Invite a person">
          {places?.most_people != null && <Intro className="mb-4">{places.people.toLocaleString("en")} of {places.most_people.toLocaleString("en")} places are taken. Disabled people need none. The operator of this system can change the number.</Intro>}
          <ApiForm method="POST" path="/users/invitations" submit="Send invitation" done="Invitation sent. The link in it works for three days." inline>
            <FormField>
              Email address
              <Input type="email" name="email" required maxLength={254} autoComplete="off" />
            </FormField>
          </ApiForm>
        </Section>
      )}

      <Section title={q ? `Matches for “${q}”` : "All people"} titleId="all">
        <form className={inline} role="search">
          <FormField>
            Name or email address
            <Input type="search" name="q" defaultValue={q} />
          </FormField>
          <Button variant="outline">Search</Button>
        </form>
        {users.length === 0 ? (
          <Empty>Nobody matches. Check the spelling, or search for a part of the name.</Empty>
        ) : (
          <ItemList>
            {users.map((user) => <Person key={user.id} user={user} manage={manage && user.id !== me.user.id} absence={may("workflows.manage") && user.status !== "disabled"} />)}
          </ItemList>
        )}
        {next_cursor && <Next href={`/people?${new URLSearchParams({ q, cursor: next_cursor })}`}>Next page</Next>}
      </Section>
    </>
  );
}

function Person({ user, manage, absence }: { user: User; manage: boolean; absence: boolean }) {
  const name = user.name || user.email;
  const path = `/users/${user.id}`;
  return (
    <Item>
      <Avatar name={name} className="size-8" />
      <ItemContent>
        {name}
        {user.name && <small>{user.email}</small>}
      </ItemContent>
      {user.status === "invited" && <Badge tone="info">Invited</Badge>}
      {user.status === "disabled" && <Badge tone="bad">Disabled</Badge>}
      {absence && <Link href={`/people/${user.id}/absence`} aria-label={`Absence of ${name}`}>Absence</Link>}
      {manage && (user.status === "disabled" ? (
        <ApiButton method="PATCH" path={path} body={{ status: "active" }} label="Enable" about={name} />
      ) : (
        <ApiButton
          method="PATCH"
          path={path}
          body={{ status: "disabled" }}
          label="Disable"
          about={name}
          question={`Disable ${name}?`}
          detail="They are signed out at once and cannot sign in again until somebody enables them. Nothing is deleted."
        />
      ))}
    </Item>
  );
}
