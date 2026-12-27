import { execFileSync } from "node:child_process";
import { randomBytes } from "node:crypto";
import { crc32, deflateSync } from "node:zlib";
import { expect, type Browser, type Locator, type Page } from "@playwright/test";

// New people and names each time, so the tests can be repeated. Several files can get the same
// number, so each needs its own people.
export const run = Date.now();
const password = `Test-${randomBytes(12).toString("hex")}`; // used only for people of this run

export const address = (tenant: string) => `http://${tenant}.localhost:8080`;

/** Runs a command in the root of the repository. */
export const command = (program: string, ...args: string[]) => execFileSync(program, args, { cwd: "../..", stdio: "pipe" });

/** Prepares a tenant with storage and invites an administrator. Another test may be preparing the same one at this moment. */
export async function prepare(tenant: string, administrator: string) {
  await expect(async () => void command("scripts/files.sh", "add", tenant, `Company ${tenant}`, administrator)).toPass({ timeout: 60_000 });
}

/** Waits for an email with this subject and returns its text. */
export async function email(browser: Browser, to: string, subject: string): Promise<string> {
  const page = await (await browser.newContext()).newPage();
  await page.goto("http://mail.localhost:8080");
  let text = "";
  await expect(async () => {
    text = await page.evaluate(async ([address, wanted]) => {
      const { messages } = await (await fetch(`/api/v1/search?query=${encodeURIComponent(`to:"${address}"`)}`)).json();
      const found = messages.find((m: { Subject: string }) => m.Subject.includes(wanted));
      return (await (await fetch(`/api/v1/message/${found.ID}`)).json()).Text;
    }, [to, subject] as const);
  }).toPass({ timeout: 20_000 });
  await page.close();
  return text;
}

/** The first page after an invitation. */
export async function enterName(page: Page, first: string) {
  await page.getByLabel("First name").fill(first);
  await page.getByLabel("Last name").fill(`Test${run}`);
  await page.getByRole("button", { name: "Continue" }).click();
}

/** Opens the invitation from the mail and signs in for the first time. */
export async function accept(browser: Browser, tenant: string, email: string, first: string): Promise<Page> {
  const page = await (await browser.newContext()).newPage();
  const problems: string[] = [];
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && /Content Security|hydrat/i.test(m.text()) && problems.push(m.text()));
  page.on("close", () => expect(problems).toEqual([]));

  await page.goto("http://mail.localhost:8080");
  let link = "";
  await expect(async () => {
    link = await page.evaluate(async (to) => {
      const { messages } = await (await fetch(`/api/v1/search?query=${encodeURIComponent(`to:"${to}"`)}`)).json();
      const mail = await (await fetch(`/api/v1/message/${messages[0].ID}`)).json();
      return mail.Text.match(/http:\/\/\S+/)[0];
    }, email);
  }).toPass({ timeout: 15_000 });
  await page.goto(link);
  await expect(page.getByRole("heading", { name: "Set up your access" })).toBeVisible();
  await page.getByRole("link", { name: "Continue" }).click();
  await enterName(page, first);
  await page.locator("#password-new").fill(password);
  await page.locator("#password-confirm").fill(password);
  await page.locator("[type=submit]").first().click();
  await expect(page.getByRole("heading", { name: "Your access is ready" })).toBeVisible();

  await page.getByRole("link", { name: "Open the documents" }).click();
  await expect(page).toHaveURL(address(tenant) + "/");
  await page.getByRole("link", { name: "Sign in" }).click();
  if (await page.locator("#username").count()) {
    await page.locator("#username").fill(email);
    await page.locator("#password").fill(password);
    await page.locator("[type=submit]").first().click();
  }
  await expect(page.getByRole("heading", { name: `Welcome, ${first} Test${run}` })).toBeVisible();
  return page;
}

export async function choose(page: Page, person: string, label = "Person") {
  const field = page.getByLabel(label, { exact: true });
  await field.fill(person);
  const list = await field.getAttribute("list"); // a page can have several of these fields
  await expect(page.locator(`datalist[id="${list}"] option[value="${person}"]`)).toBeAttached();
}

export const tab = (page: Page, name: string) => page.getByRole("navigation", { name: "Main" }).getByRole("link", { name });

/** Follows a link and waits for its page: the previous one may have fields with the same names. */
export async function open(page: Page, link: Locator, heading: string) {
  await link.click();
  await expect(page.getByRole("heading", { name: heading, level: 1, exact: true })).toBeVisible();
  await expect(page.locator("h1")).toHaveCount(1); // the previous page is really gone
}
/** Goes to another part with the navigation. On a phone a button opens it. */
export async function openTab(page: Page, name: string) {
  const menu = page.getByRole("button", { name: "Menu", exact: true });
  if (await menu.isVisible()) {
    await menu.click();
  }
  await open(page, tab(page, name), name);
}
export const openItem = (page: Page, name: string) => open(page, page.getByRole("main").getByRole("link", { name, exact: true }), name);

export const inbox = (page: Page) => page.getByRole("banner").getByRole("link", { name: /^Messages/ });

export const row = (page: Page, text: string) => page.getByRole("main").getByRole("listitem").filter({ hasText: text });

/** Waits until all pages of a document are shown as pictures. */
export async function read(page: Page, name: string, count: number) {
  const pages = page.getByRole("region", { name: `Pages of ${name}` }).getByRole("img");
  await expect(pages).toHaveCount(count, { timeout: 40_000 });
  await pages.last().scrollIntoViewIfNeeded();
  await expect(async () => expect(await pages.last().evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(1000)).toPass({ timeout: 15_000 });
}

/** A PDF with one line of text. */
export function pdf(text: string) {
  const stream = `BT /F1 24 Tf 72 720 Td (${text}) Tj ET`;
  const objects = [
    "<< /Type /Catalog /Pages 2 0 R >>",
    "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
    "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
    `<< /Length ${stream.length} >>\nstream\n${stream}\nendstream`,
    "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
  ];
  let out = "%PDF-1.4\n";
  const offsets = objects.map((object, i) => {
    const at = out.length;
    out += `${i + 1} 0 obj\n${object}\nendobj\n`;
    return `${String(at).padStart(10, "0")} 00000 n \n`;
  });
  const start = out.length;
  out += `xref\n0 6\n0000000000 65535 f \n${offsets.join("")}trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n${start}\n%%EOF\n`;
  return Buffer.from(out);
}

/** A picture of 40 x 30 grey points. */
export function png() {
  const chunk = (type: string, data: Buffer) => {
    const [length, body, sum] = [Buffer.alloc(4), Buffer.concat([Buffer.from(type), data]), Buffer.alloc(4)];
    length.writeUInt32BE(data.length);
    sum.writeUInt32BE(crc32(body));
    return Buffer.concat([length, body, sum]);
  };
  const line = Buffer.concat([Buffer.from([0]), Buffer.alloc(40, 90)]); // not filtered
  const header = Buffer.from([0, 0, 0, 40, 0, 0, 0, 30, 8, 0, 0, 0, 0]);
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk("IHDR", header), chunk("IDAT", deflateSync(Buffer.concat(Array(30).fill(line)))), chunk("IEND", Buffer.alloc(0))]);
}
