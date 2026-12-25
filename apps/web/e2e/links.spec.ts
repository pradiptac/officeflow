import { expect, test, type Browser, type Page } from "@playwright/test";
import { accept, choose, email, openItem, openTab, pdf, prepare, read, row, run } from "./helpers";

// The tenant of scripts/smoke.py: it has storage.
const tenant = "smoke-a";
const title = `Offer ${run}`;

const stranger = async (browser: Browser) => (await browser.newContext()).newPage();
const summary = (page: Page, text: string) => page.locator("summary").filter({ hasText: text });

test("links for people outside", async ({ browser }) => {
  test.setTimeout(150_000);
  const mail = `ada-l${run}@smoke-a.example`;
  const customer = `ben-${run}@customer.example`;
  await prepare(tenant, mail);
  const ada = await accept(browser, tenant, mail, "Ada");

  await openTab(ada, "Documents");
  await ada.getByRole("link", { name: "Upload documents" }).click();
  await ada.getByLabel("Files").setInputFiles({ name: "offer.pdf", mimeType: "application/pdf", buffer: pdf("Our offer") });
  await ada.getByLabel("Title", { exact: true }).fill(title);
  await ada.getByRole("button", { name: "Upload", exact: true }).click();
  await expect(ada.getByText("1 of 1 finished.")).toBeVisible({ timeout: 40_000 });
  await openTab(ada, "Documents");
  await openItem(ada, title);

  /** Fills in the open form and returns the address, which is shown only once. */
  const create = async () => {
    const field = ada.getByRole("group", { name: "The new link" }).getByRole("textbox");
    await ada.getByRole("button", { name: "Create link" }).click();
    await expect(field).toHaveValue(/^http:\/\/smoke-a\.localhost:8080\/link#[A-Z2-7]{52}$/);
    return field.inputValue();
  };

  const ben = await stranger(browser);
  const asked: string[] = [];
  ben.on("request", (r) => asked.push(r.url()));

  await test.step("with a password", async () => {
    await summary(ada, "Create a link").click();
    await ada.getByLabel("Who can open it").selectOption({ label: "With the link and a password" });
    await ada.getByLabel("Password, at least 8 characters").fill("blue horse");
    await ada.getByLabel("Note for yourself").fill("Contoso");
    const url = await create();
    await expect(row(ada, "Contoso")).toContainText("Version 1, with a password");
    await expect(row(ada, "Contoso")).toContainText("Not opened yet");

    await ben.goto(url);
    await expect(ben.getByRole("heading", { name: "A document for you" })).toBeVisible();
    await expect(ben.getByText(title)).toHaveCount(0);
    await ben.getByLabel("Password").fill("red horse");
    await ben.getByRole("button", { name: "Open" }).click();
    await expect(ben.getByRole("alert").getByText("This password is not right.")).toBeVisible();
    await ben.getByLabel("Password").fill("blue horse");
    await ben.getByRole("button", { name: "Open" }).click();
    await expect(ben.getByRole("heading", { name: title })).toBeVisible();
    await expect(ben.getByText(`Ada Test${run} shares this document with you.`)).toBeVisible();
    const [download] = await Promise.all([ben.waitForEvent("download"), ben.getByRole("button", { name: "Download" }).click()]);
    expect(download.suggestedFilename()).toBe("offer.pdf");
    const preview = ben.waitForResponse((r) => r.url().endsWith("/preview"));
    await ben.getByRole("button", { name: "Show it here" }).click();
    expect((await preview).status()).toBe(200);
    await ben.reload(); // without the password again
    await expect(ben.getByRole("heading", { name: title })).toBeVisible();
    const secret = new URL(url).hash.slice(1);
    expect(asked.filter((a) => new URL(a).pathname !== "/link" && a.includes(secret))).toEqual([]);
  });

  await test.step("who opened it, and revoking", async () => {
    await openItem(ada, "Contoso");
    await expect(row(ada, "Somebody with the link")).toContainText("Looked at once, downloaded once");
    await ada.getByRole("link", { name: title }).click();
    await row(ada, "Contoso").getByRole("button", { name: "Revoke" }).click();
    await ada.getByRole("dialog").getByRole("button", { name: "Revoke" }).click();
    await expect(row(ada, "Contoso")).toContainText("Revoked");
    await ben.getByRole("button", { name: "Download" }).click();
    await expect(ben.getByRole("heading", { name: "This document cannot be opened" })).toBeVisible();
    await expect(ben.getByText("This link does not work any more.")).toBeVisible();
  });

  await test.step("only for reading, without a download", async () => {
    await ada.reload();
    await summary(ada, "Create a link").click();
    await ada.getByLabel("What visitors can do").selectOption({ label: "Only read it in the browser" });
    await ada.getByLabel("Note for yourself").fill("Fabrikam");
    const url = await create();
    await expect(row(ada, "Fabrikam")).toContainText("Version 1, only for reading, for everyone who has the link");
    const reader = await stranger(browser);
    await reader.setViewportSize({ width: 390, height: 800 });
    await reader.goto(url);
    await expect(reader.getByRole("heading", { name: title })).toBeVisible();
    await expect(reader.getByRole("button", { name: "Download" })).toHaveCount(0);
    await reader.getByRole("button", { name: "Read the document" }).click();
    await read(reader, "offer.pdf", 1);
    expect(await reader.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await openItem(ada, "Fabrikam");
    await expect(row(ada, "Somebody with the link")).toContainText(/Visit [0-9A-F]{8}, as on the pages. Looked at once/);
    await ada.getByRole("link", { name: title }).click();
    await row(ada, "Fabrikam").getByRole("button", { name: "Revoke" }).click();
    await ada.getByRole("dialog").getByRole("button", { name: "Revoke" }).click();
    await expect(row(ada, "Fabrikam")).toContainText("Revoked");
    await reader.reload();
    await expect(reader.getByRole("heading", { name: "This document cannot be opened" })).toBeVisible();
    await reader.close();
  });

  await test.step("shared with a colleague only for reading", async () => {
    const colleague = `cleo-l${run}@smoke-a.example`;
    const document = ada.url();
    await openTab(ada, "People");
    await ada.getByLabel("Email address", { exact: true }).fill(colleague);
    await ada.getByRole("button", { name: "Send invitation" }).click();
    await expect(row(ada, colleague)).toBeVisible();
    const cleo = await accept(browser, tenant, colleague, "Cleo");
    await ada.goto(document);
    await summary(ada, "Share this document").click();
    await choose(ada, colleague);
    await ada.getByLabel("What they can do").selectOption({ label: "Only read it here" });
    await ada.getByRole("button", { name: "Share", exact: true }).click();
    await expect(row(ada, "Cleo")).toContainText("Can only read");
    await cleo.goto(document);
    await expect(cleo.getByRole("heading", { name: title })).toBeVisible();
    await expect(cleo.getByText("You can read this document here, but not download it.")).toBeVisible();
    await read(cleo, "offer.pdf", 1);
    await expect(cleo.getByRole("link", { name: /Download/ })).toHaveCount(0);
    await cleo.close();
  });

  await test.step("a confidential document, with a code by email", async () => {
    await summary(ada, "Department and who can see it").click();
    await ada.getByLabel("Seen by").selectOption("confidential");
    await ada.getByRole("button", { name: "Save access" }).click();
    await summary(ada, "Create a link").click();
    await expect(ada.getByText("The document is confidential, so the link needs the email addresses")).toBeVisible();
    await ada.getByLabel("Their email addresses, one on each line").fill(customer);
    await ada.getByLabel("How many visitors").fill("1");
    const url = await create();

    const phone = await stranger(browser);
    await phone.setViewportSize({ width: 390, height: 800 });
    await phone.goto(url);
    await phone.getByLabel("Your email address").fill(customer.toUpperCase());
    await phone.getByRole("button", { name: "Send code" }).click();
    const code = (await email(browser, customer, "Your code")).match(/\b\d{6}\b/)![0];
    await phone.getByLabel("Code").fill(code);
    await phone.getByRole("button", { name: "Open" }).click();
    await expect(phone.getByRole("heading", { name: title })).toBeVisible();
    expect(await phone.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await Promise.all([phone.waitForEvent("download"), phone.getByRole("button", { name: "Download" }).click()]);
    await ada.reload();
    await expect(row(ada, customer)).toContainText("Used up");
    await phone.close();
  });

  await test.step("the list of what is shared by link", async () => {
    await openTab(ada, "Documents");
    await ada.getByRole("link", { name: "Shared by link" }).click();
    await expect(ada.getByRole("heading", { name: "Shared by link" })).toBeVisible();
    await expect(row(ada, title)).toBeVisible();
  });

  await test.step("settings", async () => {
    await openTab(ada, "Settings");
    await expect(ada.getByLabel("Links are allowed")).toBeChecked();
    await ada.getByRole("button", { name: "Save link settings" }).click();
    await expect(ada.getByText("Settings saved.")).toBeVisible();
  });
  await ben.goto("http://smoke-a.localhost:8080/link");
  await expect(ben.getByRole("heading", { name: "This document cannot be opened" })).toBeVisible();
  await ada.close();
  await ben.close();
});
