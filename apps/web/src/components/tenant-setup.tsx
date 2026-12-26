import { afterwards, setupSteps, working, type Setup, type Tenant } from "@/lib/platform";
import { ApiButton, ApiForm } from "./api-form";
import { LocalDate } from "./local-date";
import { Refresh } from "./refresh";
import styles from "./ui.module.css";
import { FormField, Hint, Input } from "./ui/field";
import { Actions, Intro, Notice } from "./ui/text";
import { Section } from "./ui/section";

const words = { done: "Done", active: "Now", ahead: "Comes later", stopped: "Stopped" };

/** How far setting up an organization is, and what an operator can do about it. */
export function TenantSetup({ tenant: t }: { tenant: Tenant }) {
  if (t.setup === null) {
    return null;
  }
  const steps = setupSteps(t);
  const path = `/platform/tenants/${t.id}`;
  if (steps === null) {
    return <Afterwards tenant={t} setup={t.setup} path={path} />;
  }
  const { stopped, problem } = t.setup;
  return (
    <Section title="Setting up">
      {working(t) && <Refresh />}
      <ol className={styles.steps}>
        {steps.map((s) => (
          <li key={s.key} data-state={s.state} aria-current={s.state === "active" ? "step" : undefined}>
            <p><strong>{s.name}</strong> <span className={styles.stepState}>{words[s.state]}</span></p>
            <Hint>{s.what}</Hint>
          </li>
        ))}
      </ol>
      <Trouble setup={t.setup} />
      {stopped && <Notice tone="neutral">Setting up was stopped. Nothing was deleted, and the short name stays taken.</Notice>}
      <Actions>
        {(stopped || problem) && <ApiButton key={stopped ? "go" : "again"} method="POST" path={`${path}/setup/continue`} body={{}} label={stopped ? "Go on" : "Try again now"} about={t.name} />}
        {!stopped && <ApiButton method="POST" path={`${path}/setup/stop`} label="Stop" about={`setting up ${t.name}`} question={`Stop setting up ${t.name}?`} detail="Nothing is deleted. You can go on at any time." />}
      </Actions>
      <div className="mt-6 border-t pt-4">
        <ApiForm key={t.setup.admin_email} method="POST" path={`${path}/setup/continue`} submit="Correct address" done="Corrected." keep inline>
          <FormField>
            Email address of the first administrator
            <Input type="email" name="admin_email" data-as="text" required maxLength={254} defaultValue={t.setup.admin_email} autoComplete="off" />
            {stopped && <Hint as="span">Correcting it also lets setting up go on.</Hint>}
          </FormField>
        </ApiForm>
      </div>
    </Section>
  );
}

function Afterwards({ tenant: t, setup, path }: { tenant: Tenant; setup: Setup; path: string }) {
  const news = afterwards(t);
  const invited = t.status === "active" && setup.admin_email !== "";
  if (!news && !setup.problem && !invited) {
    return null;
  }
  return (
    <Section title="First administrator">
      {working(t) && <Refresh />}
      {invited && <Intro className="mb-4">{setup.admin_email} was invited. The link in the email works for three days. As long as this person has not chosen a password, you can send another one.</Intro>}
      {news && <p role="status">{news}</p>}
      <Trouble setup={setup} />
      <Actions>
        {setup.problem && setup.todo.length > 0 && <ApiButton method="POST" path={`${path}/setup/continue`} body={{}} label="Try again now" about={t.name} />}
        {invited && !setup.todo.includes("invitation") && <ApiButton method="POST" path={`${path}/invitation`} label="Send invitation again" about={setup.admin_email} />}
      </Actions>
    </Section>
  );
}

function Trouble({ setup: { problem, todo, stopped, next_try_at } }: { setup: Setup }) {
  return problem !== "" && (
    <Notice role="status">
      <p>{problem}</p>
      {todo.length > 0 && !stopped && <p>The next try is at <LocalDate value={next_try_at} time />.</p>}
    </Notice>
  );
}
