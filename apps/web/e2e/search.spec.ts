import { expect, test, type Page } from "@playwright/test";
import { accept, address, choose, open, openTab, pdf, png, prepare, row, run } from "./helpers";

// The tenant of scripts/smoke.py: it has storage.
const tenant = "smoke-a";
const [word, contract, bill, paper] = [`lighthouse${run}`, `Contract ${run}`, `Bill ${run}`, `Paper ${run}`];

/** Prepares something that other tests do with the pages. */
const api = (page: Page, method: string, path: string, body?: object) =>
  page.evaluate(async ([method, path, body]) => {
    const response = await fetch(`/api/v1${path}`, { method, headers: { "Content-Type": "application/json" }, body: body && JSON.stringify(body) });
    const text = await response.text();
    if (!response.ok) {
      throw new Error(`${path}: ${text}`);
    }
    return text ? JSON.parse(text) : null;
  }, [method, path, body] as const);

const titles = async (page: Page, ...wanted: string[]) => {
  for (const title of wanted) {
    await expect(row(page, title)).toBeVisible();
  }
  await expect(page.getByRole("heading", { level: 2, name: wanted.length === 0 ? "Nothing found" : wanted.length === 1 ? "1 document" : `${wanted.length} documents`, exact: true })).toBeVisible();
};

test("find documents and narrow the search down", async ({ browser }) => {
  test.setTimeout(150_000);
  const mail = `ada-s${run}@smoke-a.example`;
  await prepare(tenant, mail);
  const ada = await accept(browser, tenant, mail, "Ada");
  const narrow = ada.getByRole("form", { name: "Narrow down" });
  const apply = () => narrow.getByRole("button", { name: "Apply" }).click();

  await test.step("prepare three documents", async () => {
    const template = (await api(ada, "POST", "/document-templates", { name: `Agreement ${run}` })).id;
    const { revision } = await api(ada, "PATCH", `/document-templates/${template}`, {
      revision: 1,
      draft: {
        description: "", classification: "internal", tags: [], workflow: null,
        fields: [
          { key: "partner", label: "Partner", type: "text" },
          { key: "amount", label: "Amount", type: "currency", currency: "EUR", decimals: 2 },
          { key: "ends", label: "Ends", type: "date" },
          { key: "state", label: "State", type: "select", options: ["Open", "Paid"] },
          { key: "contact", label: "Contact", type: "user" },
        ],
      },
    }).then((answer) => answer ?? api(ada, "GET", `/document-templates/${template}`));
    await api(ada, "POST", `/document-templates/${template}/publish`, { revision });
    const tag = (await api(ada, "POST", "/tags", { name: `Coast ${run}`, synonyms: [`Seaside${run}`] })).id;
    const me = (await api(ada, "GET", "/me")).user.id;

    await openTab(ada, "Documents");
    await open(ada, ada.getByRole("link", { name: "Upload documents" }), "Upload documents");
    const file = (name: string, buffer: Buffer) => ({ name: `${name}.x`, mimeType: "application/octet-stream", buffer });
    await ada.getByLabel("Files").setInputFiles([file(contract, pdf(`We repaint the ${word} in spring`)), file(bill, pdf(`Paint for the ${word}`)), file(paper, png())]);
    await ada.getByRole("button", { name: "Upload", exact: true }).click();
    await expect(ada.getByText("3 of 3 finished.")).toBeVisible({ timeout: 40_000 });
    const fill = async (title: string, change: object) => {
      const { documents } = await api(ada, "GET", `/documents?q=${encodeURIComponent(title)}`);
      await api(ada, "PATCH", `/documents/${documents[0].id}`, { revision: documents[0].revision, template_id: template, ...change });
    };
    await fill(contract, { tags: [tag], fields: { partner: `Harbour${run}`, amount: "1250.50", ends: "2029-06-30", state: "Open", contact: me } });
    await fill(bill, { fields: { amount: "99.99", ends: "2026-06-30", state: "Paid" } });
  });

  await test.step("a word in the files, from any page", async () => {
    await openTab(ada, "Tags");
    await expect(async () => { // the files are read in the background
      await ada.goto(`${address(tenant)}/tags`);
      await ada.getByRole("searchbox", { name: "Search all documents" }).fill(word);
      await ada.getByRole("button", { name: "Search documents" }).click();
      await titles(ada, contract, bill);
    }).toPass({ timeout: 60_000 });
    await expect(row(ada, contract)).toContainText(`In the file: … We repaint the ${word} in spring …`);
    await expect(row(ada, contract).locator("mark")).toHaveText(word);
    await expect(ada.getByRole("searchbox", { name: "Search all documents" })).toHaveCount(0); // the page has its own
  });

  await test.step("other places are explained too", async () => {
    const words = ada.getByRole("searchbox", { name: "Words" });
    const search = async (text: string) => {
      await words.fill(text);
      await words.press("Enter");
    };
    await expect(async () => { // the fields are newer than the file
      await search("");
      await search(`harbour${run}`);
      await titles(ada, contract);
    }).toPass({ timeout: 30_000 });
    await expect(row(ada, contract)).toContainText(`In the description or a field: Harbour${run}`);
    await search(`seaside${run}`);
    await expect(row(ada, contract)).toContainText(`Another word for a tag: Seaside${run}`);
    await search(`nothing${run}`);
    await titles(ada);
    await search(word);
    await titles(ada, contract, bill);
  });

  await test.step("amounts, dates and choices of a template", async () => {
    await narrow.getByLabel("Template").selectOption({ label: `Agreement ${run}` });
    await expect(narrow.getByText("What was written into Partner is found with words")).toBeVisible();
    const amount = narrow.getByRole("group", { name: "Amount, EUR" });
    await amount.getByLabel("from").fill("99.99");
    await amount.getByLabel("to").fill("1000");
    await apply();
    await titles(ada, bill);
    await amount.getByLabel("to").fill("50");
    await apply();
    await expect(ada.getByRole("main").getByRole("alert")).toHaveText("Amount: the end is before the beginning.");
    await amount.getByLabel("from").fill("");
    await amount.getByLabel("to").fill("");
    await narrow.getByRole("group", { name: "Ends" }).getByLabel("from").fill("2026-07-01");
    await apply();
    await titles(ada, contract);
    await narrow.getByRole("group", { name: "Ends" }).getByLabel("from").fill("");
    await narrow.getByLabel("State").selectOption("Paid");
    await apply();
    await titles(ada, bill);
    await narrow.getByLabel("State").selectOption("");
    await choose(ada, mail, "Contact");
    await apply();
    await titles(ada, contract);
    await expect(narrow.getByText("Ada Test")).toBeVisible();
  });

  await test.step("the address keeps everything", async () => {
    await open(ada, ada.getByRole("main").getByRole("link", { name: contract, exact: true }), contract);
    await ada.goBack();
    await titles(ada, contract);
    await expect(narrow.getByLabel("Template").locator("option:checked")).toHaveText(`Agreement ${run}`);
    await ada.reload();
    await expect(narrow.getByText("Ada Test")).toBeVisible();
    await narrow.getByRole("link", { name: "Remove all limits" }).click();
    await titles(ada, contract, bill);
    await expect(narrow.getByLabel("Template")).toHaveValue("");
  });

  await test.step("kind of file, tag, owner and day", async () => {
    await ada.getByRole("searchbox", { name: "Words" }).fill(String(run));
    await narrow.getByLabel("Kind of file").selectOption("Picture");
    const today = await ada.evaluate(() => new Date().toLocaleDateString("sv"));
    const added = narrow.getByRole("group", { name: "Added" });
    await added.getByLabel("from").fill(today);
    await added.getByLabel("to").fill(today);
    await narrow.getByLabel("Owner").selectOption("Me");
    await apply();
    await titles(ada, paper);
    await expect(added.getByLabel("to")).toHaveValue(today);
    await narrow.getByLabel("Kind of file").selectOption("Any");
    await choose(ada, `Coast ${run}`, "Tag");
    await apply();
    await titles(ada, contract);
  });

  await test.step("a document says that its file has no text", async () => {
    await openTab(ada, "Documents");
    await open(ada, ada.getByRole("main").getByRole("link", { name: paper, exact: true }), paper);
    await expect(ada.getByLabel("Details")).toContainText("No text was found in this file. The search finds this document by its title");
  });
});
