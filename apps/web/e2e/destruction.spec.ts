import { readFileSync } from "node:fs";
import { expect, test, type Page } from "@playwright/test";
import { accept, choose, command, open, openItem, openTab, prepare, row, run } from "./helpers";

const tenant = "smoke-a";

/** Time passes. */
const sql = (query: string) => command("docker", "compose", "exec", "-T", "postgres", "psql", "-U", "postgres", "-d", "dms", "-Atc", query);

test("documents are destroyed after two people have agreed", async ({ browser }) => {
  test.setTimeout(240_000);
  const [oliveMail, omarMail] = [`olive-${run}@smoke-a.example`, `omar-${run}@smoke-a.example`];
  let saved = ""; // where the document is that was not destroyed
  const [first, second] = [`${run} draft`, `${run} copy`];
  await prepare(tenant, oliveMail);
  const olive = await accept(browser, tenant, oliveMail, "Olive");
  await openTab(olive, "People");
  await olive.getByLabel("Email address", { exact: true }).fill(omarMail);
  await olive.getByRole("button", { name: "Send invitation" }).click();
  await expect(row(olive, omarMail)).toBeVisible();
  const omar = await accept(browser, tenant, omarMail, "Omar");
  await openTab(olive, "Roles");
  await openItem(olive, "Administrator");
  await choose(olive, omarMail);
  await olive.getByRole("button", { name: "Give role" }).click();
  await expect(row(olive, `Omar Test${run}`)).toBeVisible();

  const find = async (page: Page, title: string) => {
    await openTab(page, "Documents");
    await page.getByLabel("Title or number").fill(title);
    await page.getByRole("button", { name: "Search here" }).click();
    await openItem(page, title);
  };
  const reload = (page: Page, text: string) => expect(async () => {
    await page.reload();
    await expect(page.getByText(text).first()).toBeVisible({ timeout: 1000 });
  }).toPass({ timeout: 90_000 });

  await test.step("two documents have been in the trash for a month", async () => {
    await openTab(olive, "Documents");
    await open(olive, olive.getByRole("link", { name: "Upload documents" }), "Upload documents");
    await olive.getByLabel("Files").setInputFiles([first, second].map((name) => ({ name: `${name}.txt`, mimeType: "text/plain", buffer: Buffer.from(name) })));
    await olive.getByRole("button", { name: "Upload", exact: true }).click();
    await expect(olive.getByText("2 of 2 finished.")).toBeVisible({ timeout: 40_000 });
    for (const title of [first, second]) {
      await find(olive, title);
      await olive.getByRole("button", { name: /^Move to trash/ }).click();
      await olive.getByRole("dialog").getByRole("button", { name: "Move to trash" }).click();
      await expect(olive.getByRole("heading", { name: "Documents", level: 1 })).toBeVisible();
    }
    sql(`UPDATE documents SET deleted_at = now() - interval '31 days' WHERE title LIKE '${run} %'`);
  });

  await test.step("one person asks", async () => {
    await openTab(olive, "Retention");
    await open(olive, olive.getByRole("navigation", { name: "What to show" }).getByRole("link", { name: "Destruction" }), "Destruction");
    await open(olive, olive.getByRole("link", { name: "Ask for destruction" }), "Ask for destruction");
    await olive.getByLabel("Title or number").fill(String(run));
    await olive.getByRole("button", { name: "Search here" }).click();
    await expect(olive.getByRole("checkbox")).toHaveCount(3);
    await olive.getByLabel("Choose all").check();
    await expect(olive.getByRole("checkbox", { name: second })).toBeChecked();
    await olive.getByLabel("Why can they be destroyed?").fill("Only drafts");
    await olive.getByRole("button", { name: "Send request" }).click();
    await expect(olive.getByRole("heading", { name: "Destroy 2 documents" })).toBeVisible();
    await expect(olive.getByRole("button", { name: "Withdraw request" })).toBeVisible();
    await expect(olive.getByRole("button", { name: /^Approve/ })).toHaveCount(0);
  });

  await test.step("another one approves, and one document is saved", async () => {
    await omar.goto(new URL("/messages", omar.url()).href);
    await omar.getByRole("link", { name: "Request to destroy documents" }).first().click();
    await expect(omar.getByRole("heading", { name: "Destroy 2 documents" })).toBeVisible();
    await omar.getByRole("button", { name: /^Approve/ }).click();
    await omar.getByRole("dialog", { name: "Destroy 2 documents for good?" }).getByRole("button", { name: "Approve" }).click();
    await expect(omar.getByText("Not destroyed before")).toBeVisible();
    await olive.reload();
    await openItem(olive, second);
    await expect(olive.getByText("This document will be destroyed for good")).toBeVisible();
    await olive.getByRole("button", { name: /^Restore/ }).click();
    await expect(olive.getByText("is in the trash since")).toHaveCount(0);
    await omar.reload();
    await expect(row(omar, second)).toContainText("Would be kept, because it is not in the trash");
  });

  await test.step("when the time has come, the certificate is what is left", async () => {
    const id = omar.url().split("/").at(-1);
    sql(`UPDATE destruction_requests SET due_at = now() WHERE id = '${id}'`);
    await reload(omar, "Is being destroyed");
    await expect(row(omar, second)).toContainText("Kept, because it is not in the trash");
    sql(`UPDATE destruction_items SET begun_at = now() - interval '4 minutes' WHERE request_id = '${id}' AND state = 'destroying'`);
    await reload(omar, "Certificate of destruction");
    await expect(omar.getByRole("heading", { name: first })).toBeVisible();
    await expect(omar.getByRole("list", { name: `Versions of ${first}` })).toContainText("SHA-256");
    await find(olive, second);
    await expect(olive.getByRole("link", { name: "Download", exact: true })).toBeVisible();
    saved = olive.url();
    await openTab(olive, "Documents");
    await olive.getByRole("navigation", { name: "Places" }).getByRole("link", { name: "Trash" }).click();
    await expect(olive.getByRole("heading", { name: "Trash" })).toBeVisible();
    await olive.getByLabel("Title or number").fill(first);
    await olive.getByRole("button", { name: "Search here" }).click();
    await expect(olive.getByText("Nothing here matches")).toBeVisible();
  });

  await test.step("the audit log tells the whole story", async () => {
    await olive.goto(saved);
    await open(olive, olive.getByRole("link", { name: "What happened with this document" }), "Audit log");
    await expect(row(olive, "kept a document, because it may not be destroyed")).toContainText("Refused");
    await expect(row(olive, "Omar").filter({ hasText: "approved the destruction of documents" })).toBeVisible();
    await openTab(olive, "Audit log");
    await expect(olive.getByLabel("Number of a document")).toHaveValue("");
    await olive.getByLabel("What happened").selectOption("Destroyed a document");
    await olive.getByRole("button", { name: "Apply" }).click();
    const gone = row(olive, "destroyed a document").first();
    await expect(gone).toContainText("The system");
    await expect(row(olive, "approved the destruction")).toHaveCount(0);
    await gone.getByText("Details").click();
    await expect(gone.getByRole("definition").filter({ hasText: "Omar" })).toBeVisible();

    const download = olive.waitForEvent("download");
    await olive.getByRole("button", { name: "Export as a table" }).click();
    expect((await download).suggestedFilename()).toMatch(/^audit-log-.*\.csv$/);
    expect(readFileSync(await (await download).path(), "utf8")).toContain("document.destroyed");
    await expect(olive.getByText("This was written into the audit log")).toBeVisible();
    await olive.getByLabel("What happened").selectOption("Exported the audit log");
    await olive.getByRole("button", { name: "Apply" }).click();
    await expect(row(olive, "Olive").first()).toContainText("exported the audit log");
  });
});
