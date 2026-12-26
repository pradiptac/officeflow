import { expect, test, type Page } from "@playwright/test";
import { accept, choose, open, openItem, openTab, prepare, row, run, tab } from "./helpers";

const tenant = "smoke-a";
const fold = (page: Page, text: string) => page.locator("summary").filter({ hasText: text });

test("retention rules, the archive and legal holds", async ({ browser }) => {
  test.setTimeout(150_000);
  const [adaMail, bobMail] = [`rita-${run}@smoke-a.example`, `ravi-${run}@smoke-a.example`];
  const [finance, rule, title, lawsuit] = [`Finance ${run}`, `Invoices ${run}`, `${run} bill`, `Acme against Miller ${run}`];
  await prepare(tenant, adaMail);
  const ada = await accept(browser, tenant, adaMail, "Ada");
  await openTab(ada, "People");
  await ada.getByLabel("Email address", { exact: true }).fill(bobMail);
  await ada.getByRole("button", { name: "Send invitation" }).click();
  await expect(row(ada, bobMail)).toBeVisible();
  const bob = await accept(browser, tenant, bobMail, "Bob");
  await openTab(ada, "Departments");
  await ada.getByLabel("Name", { exact: true }).fill(finance);
  await ada.getByRole("button", { name: "Add department" }).click();
  await openItem(ada, finance);
  await choose(ada, bobMail);
  await ada.getByRole("checkbox").check();
  await ada.getByRole("button", { name: "Add member" }).click();
  await expect(row(ada, bobMail)).toBeVisible();
  const document = async (page: Page) => {
    await openTab(page, "Documents");
    await page.getByLabel("Title or number").fill(title);
    await page.getByRole("button", { name: "Search here" }).click();
    await openItem(page, title);
  };

  await test.step("a rule for the new documents of a department", async () => {
    await openTab(ada, "Retention");
    await ada.getByLabel("Name", { exact: true }).fill(rule);
    await ada.getByLabel("How many").fill("8");
    await ada.getByLabel("Begins").selectOption("At the end of that financial year");
    await ada.getByRole("button", { name: "Add rule" }).click();
    await expect(row(ada, rule)).toContainText("8 years from the end of the financial year in which it is added");
    await openTab(ada, "Departments");
    await openItem(ada, finance);
    await ada.getByLabel("How long new documents are kept").selectOption(rule);
    await ada.getByRole("button", { name: "Save rule" }).click();
    await expect(ada.getByText("Saved. It counts for new documents.")).toBeVisible();

    await openTab(bob, "Documents");
    await open(bob, bob.getByRole("link", { name: "Upload documents" }), "Upload documents");
    await bob.getByRole("combobox", { name: "Department" }).selectOption({ label: finance });
    await bob.getByLabel("Files").setInputFiles({ name: `${title}.txt`, mimeType: "text/plain", buffer: Buffer.from("Bill") });
    await bob.getByRole("button", { name: "Upload", exact: true }).click();
    await expect(bob.getByText("1 of 1 finished.")).toBeVisible({ timeout: 40_000 });
    await document(bob);
    await expect(bob.getByText("Kept until")).toBeVisible();
    await expect(tab(bob, "Retention")).toHaveCount(0);
    await expect(tab(bob, "Audit log")).toHaveCount(0);
    await expect(bob.getByRole("link", { name: "What happened with this document" })).toHaveCount(0);
    await expect(fold(bob, "Choose another rule")).toHaveCount(0);
  });

  await test.step("the archive protects a document from everybody", async () => {
    await bob.getByRole("button", { name: /^Archive/ }).click();
    await bob.getByRole("dialog").getByRole("button", { name: "Archive" }).click();
    await expect(bob.getByText("In the archive since")).toBeVisible();
    for (const gone of ["Add a new version", "Title and description", "Tags", "Start a workflow"]) {
      await expect(fold(bob, gone)).toHaveCount(0);
    }
    await expect(bob.getByLabel("Write a comment")).toHaveCount(0);
    await expect(bob.getByRole("button", { name: /^(Move to trash|Take out)/ })).toHaveCount(0);
    await openTab(bob, "Documents");
    await bob.getByRole("navigation", { name: "Places" }).getByRole("link", { name: "Archive" }).click();
    await expect(bob.getByRole("heading", { name: "Archive" })).toBeVisible();
    await expect(row(bob, title)).toContainText("Archived");

    await document(ada);
    await ada.getByRole("button", { name: /^Take out of the archive/ }).click();
    await ada.getByRole("dialog").getByRole("button", { name: "Take out of the archive" }).click();
    await expect(ada.getByText("In the archive since")).toHaveCount(0);
  });

  await test.step("a legal hold stops the trash until it is released", async () => {
    await openTab(ada, "Retention");
    await ada.getByRole("link", { name: "Legal holds" }).click();
    await expect(ada.getByRole("heading", { name: "Add a legal hold" })).toBeVisible();
    await ada.getByLabel("Name", { exact: true }).fill(lawsuit);
    await ada.getByLabel("Reason").fill("The court has asked for all bills.");
    await ada.getByRole("button", { name: "Add legal hold" }).click();
    await expect(row(ada, lawsuit)).toContainText("0 documents");
    await document(ada);
    await fold(ada, "Put it under a legal hold").click();
    await ada.getByRole("combobox", { name: "Legal hold" }).selectOption(lawsuit);
    await ada.getByRole("button", { name: "Add to this hold" }).click();
    await expect(ada.getByRole("list", { name: "Legal holds" })).toContainText("The court has asked");

    await document(bob);
    await expect(bob.getByText("Under a legal hold.")).toBeVisible();
    await expect(bob.getByText(lawsuit)).toHaveCount(0);
    await expect(bob.getByRole("button", { name: /^Move to trash/ })).toHaveCount(0);
    await expect(fold(bob, "Title and description")).toHaveCount(0);
    await expect(fold(bob, "Add a new version")).toBeVisible();

    await openItem(ada, lawsuit);
    await expect(row(ada, title)).toBeVisible();
    await ada.getByLabel("Why does it end?").fill("Settled");
    await ada.getByRole("button", { name: "Release legal hold" }).click();
    await expect(ada.getByText("until then")).toBeVisible();
    await bob.reload();
    await bob.getByRole("button", { name: /^Move to trash/ }).click();
    await bob.getByRole("dialog").getByRole("button", { name: "Move to trash" }).click();
    await expect(bob.getByRole("heading", { name: "Documents" })).toBeVisible();
  });

  await test.step("templates and workflows remember their part", async () => {
    await openTab(ada, "Templates");
    await ada.getByLabel("Name", { exact: true }).fill(`Voucher ${run}`);
    await ada.getByRole("button", { name: "Add template" }).click();
    await openItem(ada, `Voucher ${run}`);
    await ada.getByLabel("Retention rule").selectOption(rule);
    await ada.getByRole("button", { name: "Save draft" }).click();
    await expect(ada.getByText("Draft saved.")).toBeVisible();
    await ada.reload();
    await expect(ada.getByLabel("Retention rule").locator("option:checked")).toHaveText(rule);

    await openTab(ada, "Workflows");
    await open(ada, ada.getByRole("link", { name: "Build workflows" }), "Build workflows");
    await ada.getByLabel("Name", { exact: true }).fill(`Filing ${run}`);
    await ada.getByRole("button", { name: "Add workflow" }).click();
    await openItem(ada, `Filing ${run}`);
    await ada.getByRole("checkbox", { name: /^Archive the document/ }).check();
    await ada.getByRole("button", { name: "Save draft" }).click();
    await expect(ada.getByText("Draft saved.")).toBeVisible();
    await ada.reload();
    await expect(ada.getByRole("checkbox", { name: /^Archive the document/ })).toBeChecked();
  });
});
