import { expect, test, type Page } from "@playwright/test";
import { accept, address, choose, open, openItem, openTab, prepare, row, run } from "./helpers";

// The tenant of scripts/smoke.py: it has storage.
const tenant = "smoke-a";
const [invoice, bill, checked] = [`Invoice ${run}`, `Bill ${run}`, `Checked ${run}`];

const editor = (page: Page) => page.locator("main form").first();
const preview = (page: Page) => page.getByRole("region", { name: "What people fill in" });
const details = (page: Page) => page.getByLabel("Details");
const summary = (page: Page, text: string) => page.locator("summary").filter({ hasText: text });

async function addField(page: Page, name: string, type: string, more?: (field: ReturnType<Page["locator"]>) => Promise<void>) {
  await editor(page).getByRole("button", { name: "Add a field" }).click();
  const field = editor(page).locator("ol > li").last();
  await field.getByLabel("Name of the field").fill(name);
  await field.getByLabel("Type").selectOption(type);
  await more?.(field);
}

async function publish(page: Page) {
  await editor(page).getByRole("button", { name: "Publish" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Publish" }).click();
  await expect(page.getByText("Published.", { exact: true })).toBeVisible();
}

test("templates and tags, from the first draft to a second version", async ({ browser }) => {
  test.setTimeout(150_000);
  const [ada, bob] = [`ada-t${run}@smoke-a.example`, `bob-t${run}@smoke-a.example`];
  await prepare(tenant, ada);
  const admin = await accept(browser, tenant, ada, "Ada");

  await test.step("tags", async () => {
    await openTab(admin, "Tags");
    const add = async (name: string, words = "", restricted = false) => {
      await admin.getByLabel("Name", { exact: true }).fill(name);
      await admin.getByLabel("Other words for it").fill(words);
      await admin.getByLabel("Restricted").setChecked(restricted);
      await admin.getByRole("button", { name: "Add tag" }).click();
      await expect(admin.getByText("Tag added.")).toBeVisible();
    };
    await add(bill, `Receipt ${run}\nFactura ${run}`);
    await add(checked, "", true);
    await admin.getByLabel("Tag or another word").fill(`receipt ${run}`);
    await admin.getByRole("main").getByRole("button", { name: "Search" }).click();
    await expect(row(admin, bill)).toContainText("0 documents");
    await expect(row(admin, checked)).toHaveCount(0);
  });

  await test.step("build a template", async () => {
    await openTab(admin, "Templates");
    await admin.getByLabel("Name", { exact: true }).fill(invoice);
    await admin.getByLabel("Code in document numbers").fill("INV");
    await admin.getByRole("button", { name: "Add template" }).click();
    await openItem(admin, invoice);
    await editor(admin).getByLabel("Description").fill("Bills from suppliers");
    await editor(admin).getByLabel("Suggested tags").getByRole("textbox").fill(`factura ${run}`);
    await editor(admin).getByRole("button", { name: `Add the tag ${bill}` }).click();
    await addField(admin, "Amount", "currency", async (field) => {
      await field.getByLabel("Currency", { exact: true }).fill("eur");
      await field.getByLabel("Required").check();
    });
    await addField(admin, "State", "select", async (field) => {
      await field.getByLabel("Choices, one per line").fill("Open\nPaid");
      await field.getByLabel("Filled in at first").selectOption("Open");
    });
    await addField(admin, "Paid on", "date", async (field) => {
      await field.getByLabel("Show this field").selectOption("Depending on State");
      await field.getByRole("checkbox", { name: "Paid", exact: true }).check();
      await field.getByLabel("Required").check();
    });
    await addField(admin, "Approved by", "user");
    await addField(admin, "Order", "document");

    // The preview shows the form at once.
    await expect(preview(admin).getByLabel("Paid on")).toHaveCount(0);
    await preview(admin).getByLabel("State").selectOption("Paid");
    await expect(preview(admin).getByLabel("Paid on")).toBeVisible();
    await editor(admin).getByRole("button", { name: "Save draft" }).click();
    await expect(admin.getByText("Draft saved.")).toBeVisible();
    await expect(admin.getByText("Not published yet")).toBeVisible();
    await publish(admin);
    await expect(row(admin, "Version 1")).toContainText("In use");
  });

  await test.step("upload with the template", async () => {
    await openTab(admin, "Documents");
    await open(admin, admin.getByRole("link", { name: "Upload documents" }), "Upload documents");
    const form = admin.locator("main form").first();
    const file = (name: string) => ({ name, mimeType: "application/octet-stream", buffer: Buffer.from("x") });
    await form.getByLabel("Files").setInputFiles(file(`order ${run}.txt`));
    await form.getByRole("button", { name: "Upload" }).click();
    await expect(admin.getByText("1 of 1 finished.")).toBeVisible({ timeout: 40_000 });

    await form.getByLabel("Files").setInputFiles(file(`supplier ${run}.txt`));
    await form.getByLabel("Template").selectOption({ label: invoice });
    await expect(form.getByText("Bills from suppliers")).toBeVisible();
    await expect(form.getByLabel("State")).toHaveValue("Open");
    await form.getByLabel("State").selectOption("Paid");
    await form.getByLabel("Amount").fill("1234.5");
    await form.getByLabel("Paid on").fill("2026-12-31");
    expect(await form.evaluate((f: HTMLFormElement) => f.checkValidity())).toBe(true); // the rest is optional
    await choose(admin, ada, "Approved by (optional)");
    const order = form.getByLabel("Order (optional)");
    await order.fill(`order ${run}`);
    const number = await admin.locator(`datalist option:text-is("order ${run}")`).getAttribute("value");
    await order.fill(number!);
    await form.getByRole("button", { name: `Add the tag ${bill}` }).click(); // suggested by the template
    await form.getByRole("button", { name: "Upload" }).click();
    await expect(admin.getByText("2 of 2 finished.")).toBeVisible({ timeout: 40_000 });

    // The next file is another document, so nothing of the last one stays.
    await form.getByLabel("Files").setInputFiles(file("next.txt"));
    await expect(form.getByLabel("Amount")).toHaveValue("");
    await expect(form.getByLabel("State")).toHaveValue("Open");
    await expect(form.getByRole("button", { name: `Remove the tag ${bill}` })).toHaveCount(0);
  });

  await test.step("the document shows and changes its fields", async () => {
    await openTab(admin, "Documents");
    await admin.getByLabel("Template").selectOption({ label: invoice });
    await admin.getByRole("button", { name: "Search here" }).click();
    await expect(admin.locator("section[aria-labelledby=place]").getByRole("link", { name: /^order/ })).toHaveCount(0);
    await openItem(admin, `supplier ${run}`);
    await expect(details(admin)).toContainText("€1,234.50");
    await expect(details(admin)).toContainText("Dec 31, 2026");
    await expect(details(admin)).toContainText(`Ada Test${run}`);
    await expect(details(admin).getByRole("link", { name: `order ${run}` })).toBeVisible();

    await summary(admin, "Fields").click();
    await admin.getByLabel("State").selectOption("Open"); // hides "Paid on"
    await admin.getByRole("button", { name: "Save fields" }).click();
    await expect(details(admin)).not.toContainText("Paid on");
    await expect(details(admin)).toContainText(`Ada Test${run}`); // was not chosen again

    await summary(admin, "Tags").click();
    await admin.getByLabel("Tags (optional)").fill(checked.toLowerCase());
    await expect(admin.getByRole("button", { name: `Add the tag ${checked}` })).toBeVisible();
    await admin.getByLabel("Tags (optional)").press("Enter");
    await admin.getByRole("button", { name: "Save tags" }).click();
    await expect(details(admin).getByRole("link", { name: checked })).toBeVisible();
    await details(admin).getByRole("link", { name: bill }).click();
    await expect(admin.getByText(`With the tag ${bill}`)).toBeVisible();
    await expect(admin.locator("section[aria-labelledby=place] form > ul > li")).toHaveCount(1);
  });

  await test.step("a second version changes no existing document", async () => {
    await openTab(admin, "Templates");
    await openItem(admin, invoice);
    await editor(admin).locator("summary").filter({ hasText: "Amount" }).click();
    await expect(editor(admin).getByLabel("Type").first()).toBeDisabled();
    await addField(admin, "Cost centre", "text", (field) => field.getByLabel("Required").check());

    // Leaving without saving asks first.
    let asked = 0;
    admin.once("dialog", (dialog) => { asked++; void dialog.dismiss(); });
    await admin.getByRole("link", { name: "All templates" }).click();
    expect(asked).toBe(1);

    // Somebody else saves meanwhile. What was entered here stays.
    const id = admin.url().split("/").pop();
    const other = await admin.evaluate(async (path) => {
      const template = await (await fetch(path)).json();
      return (await fetch(path, { method: "PATCH", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ revision: template.revision, code: "INVO" }) })).status;
    }, `/api/v1/document-templates/${id}`);
    expect(other).toBe(204);
    await editor(admin).getByRole("button", { name: "Save draft" }).click();
    await expect(admin.getByText("Somebody else has changed this template.")).toBeVisible();
    await expect(editor(admin).locator("summary").filter({ hasText: "Cost centre" })).toBeVisible();
    admin.once("dialog", (dialog) => void dialog.accept());
    await admin.reload();
    await addField(admin, "Cost centre", "text", (field) => field.getByLabel("Required").check());
    await publish(admin);
    await expect(row(admin, "Version 2")).toContainText("In use");

    await openTab(admin, "Documents");
    await openItem(admin, `supplier ${run}`);
    await expect(admin.getByText("Made with version 1 of the template.")).toBeVisible();
    await summary(admin, "Fields").click();
    await expect(admin.getByLabel("Cost centre")).toHaveCount(0);
    await admin.getByRole("combobox", { name: "Template", exact: true }).selectOption({ label: `${invoice}, newest version` });
    await expect(admin.getByLabel("Amount")).toHaveValue("1234.50");
    await admin.getByLabel("Cost centre").fill("4711");
    await admin.getByRole("button", { name: "Save fields" }).click();
    await expect(details(admin)).toContainText("4711");
    await expect(admin.getByText("Made with version 1 of the template.")).toHaveCount(0);
  });

  await test.step("merge a tag", async () => {
    await openTab(admin, "Tags");
    await admin.getByLabel("Tag or another word").fill(String(run));
    await admin.getByRole("main").getByRole("button", { name: "Search" }).click();
    await openItem(admin, checked);
    const into = admin.getByLabel("Tag that stays");
    await into.fill(bill);
    await expect(admin.locator(`datalist option[value="${bill}"]`)).toBeAttached();
    await admin.getByRole("button", { name: "Merge", exact: true }).click();
    await expect(admin.getByRole("heading", { name: "Tags", level: 1 })).toBeVisible();
    await admin.getByLabel("Tag or another word").fill(checked);
    await admin.getByRole("main").getByRole("button", { name: "Search" }).click();
    await expect(row(admin, bill)).toContainText("1 document");
  });

  await test.step("others only read", async () => {
    await openTab(admin, "People");
    await admin.getByLabel("Email address", { exact: true }).fill(bob);
    await admin.getByRole("button", { name: "Send invitation" }).click();
    await expect(row(admin, bob)).toBeVisible();
    const member = await accept(browser, tenant, bob, "Bob");
    await expect(member.getByRole("link", { name: "Templates" })).toHaveCount(0);
    await openTab(member, "Tags");
    await expect(member.getByRole("heading", { name: "Add a tag" })).toHaveCount(0);
    await member.goto(`${address(tenant)}/templates`);
    await expect(member.getByText("You do not have permission to change templates.")).toBeVisible();
    await member.close();
  });

  await test.step("on a phone", async () => {
    await admin.setViewportSize({ width: 390, height: 800 });
    await openTab(admin, "Templates");
    await openItem(admin, invoice);
    await editor(admin).locator("summary").first().click();
    expect(await admin.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  });
  await admin.close();
});
