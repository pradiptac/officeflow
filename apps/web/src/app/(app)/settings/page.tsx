import type { Metadata } from "next";
import { ApiForm } from "@/components/api-form";
import styles from "@/components/ui.module.css";
import { Intro } from "@/components/ui/text";
import { Section } from "@/components/ui/section";
import { Check, Checkbox, FormField, FieldSet, Hint, Input, Select } from "@/components/ui/field";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import type { DocumentSettings, LinkSettings } from "@/lib/types";
import { zones } from "@/lib/zones";

export const metadata: Metadata = { title: "Settings" };

const parts = [
  ["{company}", "the company code"],
  ["{department}", "the code of the department, or of the one above it. GEN if there is none"],
  ["{template}", "the code of the template. DOC without a template or code"],
  ["{year}", "the year, such as 2026"],
  ["{financial_year}", "the financial year, such as 2026-27"],
  ["{sequence}", "the running number. It is required"],
] as const;

const months = Array.from({ length: 12 }, (_, month) => new Date(Date.UTC(2026, month)).toLocaleDateString("en", { month: "long", timeZone: "UTC" }));

export default async function Settings() {
  if (!(await signedIn()).may("settings.manage")) {
    return (
      <>
        <h1>Settings</h1>
        <Intro>You do not have permission to change settings. Ask an administrator if you need it.</Intro>
      </>
    );
  }
  const [settings, links] = await Promise.all([load<DocumentSettings>("/document-settings"), load<LinkSettings>("/external-link-settings")]);
  return (
    <>
      <h1>Settings</h1>
      <Section title="Documents">
        <p>The first document without a department gets a number like</p>
        <p id="example" className="text-2xl font-semibold tracking-tight tabular-nums">{settings.example}</p>
        <Intro>Changes to the number count for new documents. Existing documents keep theirs.</Intro>
        <div className="mt-3">
          <ApiForm method="PUT" path="/document-settings" submit="Save settings" done="Settings saved." keep>
            <FormField>
              Company code
              <Input name="company_code" defaultValue={settings.company_code} required maxLength={20} pattern="[A-Z0-9\-]+" title="Capital letters, digits and -" autoComplete="off" />
            </FormField>
            <FormField>
              Format
              <Input name="number_format" defaultValue={settings.number_format} required maxLength={100} autoComplete="off" spellCheck={false} aria-describedby="parts" />
            </FormField>
            <dl id="parts" className={styles.parts}>
              {parts.map(([part, meaning]) => <div key={part}><dt>{part}</dt><dd>{meaning}</dd></div>)}
            </dl>
            <FormField>
              Financial year starts in
              <Select name="financial_year_start" data-as="number" defaultValue={settings.financial_year_start}>
                {months.map((name, i) => <option key={name} value={i + 1}>{name}</option>)}
              </Select>
            </FormField>
            <FormField>
              Time zone, which decides when a year begins
              <Select name="time_zone" defaultValue={settings.time_zone}>
                {zones(settings.time_zone).map((zone) => <option key={zone}>{zone}</option>)}
              </Select>
            </FormField>
            <FieldSet aria-describedby="languages">
              <legend>Languages of scanned pages</legend>
              <Hint id="languages">
                The search also finds the words in scans and pictures. For this it must know their languages. Choose only those you need, because each one makes it slower. After a change, all scans are read again, which can take a while.
              </Hint>
              {["Main language", "Second language", "Third language", "Fourth language"].map((label, i) => (
                <FormField key={label}>
                  {label}
                  <Select name="text_languages[]" defaultValue={settings.text_languages[i] ?? ""} required={i === 0}>
                    {i > 0 && <option value="">None</option>}
                    {settings.languages.map((l) => <option key={l.code} value={l.code}>{l.name}</option>)}
                  </Select>
                </FormField>
              ))}
            </FieldSet>
          </ApiForm>
        </div>
      </Section>
      <Section title="Links for people outside">
        <Intro>With a link somebody without an account can open one document. Only people with a role for it can make links.</Intro>
        <div className="mt-3">
          <ApiForm method="PUT" path="/external-link-settings" submit="Save link settings" done="Settings saved." keep>
            <Check>
              <Checkbox name="enabled" defaultChecked={links.enabled} /> Links are allowed. Without this, all existing links stop at once too
            </Check>
            <Check>
              <Checkbox name="protected" defaultChecked={links.protected} /> Every new link needs a password or a code by email
            </Check>
            <FormField>
              A new link works for at most this many days
              <Input type="number" name="max_days" data-as="number" defaultValue={links.max_days} required min={1} max={365} />
            </FormField>
          </ApiForm>
        </div>
      </Section>
    </>
  );
}
