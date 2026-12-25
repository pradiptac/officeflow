import type { Metadata } from "next";
import { ApiForm } from "@/components/api-form";
import styles from "@/components/ui.module.css";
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
        <p className={styles.intro}>You do not have permission to change settings. Ask an administrator if you need it.</p>
      </>
    );
  }
  const [settings, links] = await Promise.all([load<DocumentSettings>("/document-settings"), load<LinkSettings>("/external-link-settings")]);
  return (
    <>
      <h1>Settings</h1>
      <section className={styles.section}>
        <h2>Documents</h2>
        <p>The first document without a department gets a number like</p>
        <p id="example" className={styles.figure}>{settings.example}</p>
        <p className={styles.intro}>Changes to the number count for new documents. Existing documents keep theirs.</p>
        <div className={styles.after}>
          <ApiForm method="PUT" path="/document-settings" submit="Save settings" done="Settings saved." keep>
            <label className={styles.field}>
              Company code
              <input name="company_code" defaultValue={settings.company_code} required maxLength={20} pattern="[A-Z0-9\-]+" title="Capital letters, digits and -" autoComplete="off" />
            </label>
            <label className={styles.field}>
              Format
              <input name="number_format" defaultValue={settings.number_format} required maxLength={100} autoComplete="off" spellCheck={false} aria-describedby="parts" />
            </label>
            <dl id="parts" className={styles.parts}>
              {parts.map(([part, meaning]) => <div key={part}><dt>{part}</dt><dd>{meaning}</dd></div>)}
            </dl>
            <label className={styles.field}>
              Financial year starts in
              <select name="financial_year_start" data-as="number" defaultValue={settings.financial_year_start}>
                {months.map((name, i) => <option key={name} value={i + 1}>{name}</option>)}
              </select>
            </label>
            <label className={styles.field}>
              Time zone, which decides when a year begins
              <select name="time_zone" defaultValue={settings.time_zone}>
                {zones(settings.time_zone).map((zone) => <option key={zone}>{zone}</option>)}
              </select>
            </label>
            <fieldset className={styles.group} aria-describedby="languages">
              <legend>Languages of scanned pages</legend>
              <p id="languages" className={styles.hint}>
                The search also finds the words in scans and pictures. For this it must know their languages. Choose only those you need, because each one makes it slower. After a change, all scans are read again, which can take a while.
              </p>
              {["Main language", "Second language", "Third language", "Fourth language"].map((label, i) => (
                <label key={label} className={styles.field}>
                  {label}
                  <select name="text_languages[]" defaultValue={settings.text_languages[i] ?? ""} required={i === 0}>
                    {i > 0 && <option value="">None</option>}
                    {settings.languages.map((l) => <option key={l.code} value={l.code}>{l.name}</option>)}
                  </select>
                </label>
              ))}
            </fieldset>
          </ApiForm>
        </div>
      </section>
      <section className={styles.section}>
        <h2>Links for people outside</h2>
        <p className={styles.intro}>With a link somebody without an account can open one document. Only people with a role for it can make links.</p>
        <div className={styles.after}>
          <ApiForm method="PUT" path="/external-link-settings" submit="Save link settings" done="Settings saved." keep>
            <label className={styles.check}>
              <input type="checkbox" name="enabled" defaultChecked={links.enabled} /> Links are allowed. Without this, all existing links stop at once too
            </label>
            <label className={styles.check}>
              <input type="checkbox" name="protected" defaultChecked={links.protected} /> Every new link needs a password or a code by email
            </label>
            <label className={styles.field}>
              A new link works for at most this many days
              <input type="number" name="max_days" data-as="number" defaultValue={links.max_days} required min={1} max={365} />
            </label>
          </ApiForm>
        </div>
      </section>
    </>
  );
}
