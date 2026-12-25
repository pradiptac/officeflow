import { expect, test, type Page } from "@playwright/test";
import { accept, address, choose, command, open, openItem, openTab, row, run } from "./helpers";

// The tenant of scripts/smoke.py: it has storage.
const tenant = "smoke-a";
const mail = (name: string) => `${name}-w${run}@smoke-a.example`;
const [ada, bob, cleo] = [mail("ada"), mail("bob"), mail("cleo")];
const [contract, release] = [`Contract ${run}`, `Release ${run}`];

const summary = (page: Page, text: string) => page.locator("summary").filter({ hasText: text });
const slip = (page: Page) => page.getByRole("region", { name: "Workflow" });

/** Sends a request to the API as the person who is signed in. */
const api = (page: Page, method: string, path: string, body?: object) =>
  page.evaluate(async ([m, p, b]) => {
    const response = await fetch(`/api/v1${p}`, { method: m, headers: { "Content-Type": "application/json" }, body: b });
    const text = await response.text();
    if (!response.ok) {
      throw new Error(`${m} ${p}: ${text}`);
    }
    return text ? JSON.parse(text) : null;
  }, [method, path, body && JSON.stringify(body)] as const);

test("a document on its way through a workflow", async ({ browser }) => {
  test.setTimeout(150_000);
  command("scripts/files.sh", "add", tenant, `Company ${tenant}`, ada);
  const admin = await accept(browser, tenant, ada, "Ada");
  await openTab(admin, "People");
  for (const one of [bob, cleo]) {
    await admin.getByLabel("Email address", { exact: true }).fill(one);
    await admin.getByRole("button", { name: "Send invitation" }).click();
    await expect(row(admin, one)).toBeVisible();
  }
  const [lawyer, boss] = [await accept(browser, tenant, bob, "Bob"), await accept(browser, tenant, cleo, "Cleo")];
  const id = async (page: Page) => (await api(page, "GET", "/me")).user.id as string;

  await test.step("a workflow and the template that suggests it", async () => {
    const kind = (await api(admin, "POST", "/document-templates", { name: contract })).id;
    await api(admin, "POST", `/document-templates/${kind}/publish`, { revision: 1 });
    const flow = (await api(admin, "POST", "/workflow-templates", { name: release })).id;
    const steps = [
      { key: "law", name: "Legal check", type: "approval", mode: "any", people: [{ type: "user", id: await id(lawyer) }], send_back: "author", due_days: 3 },
      { key: "size", name: "Visibility", type: "choice", branches: [{ name: "Confidential", if: [{ about: "classification", is: "one_of", values: ["confidential"] }], steps: [{ key: "boss", name: "Signature", type: "approval", mode: "any", people: [{ type: "user", id: await id(boss) }], can_reject: true }] }, { name: "Otherwise", steps: [] }] },
    ];
    await api(admin, "PATCH", `/workflow-templates/${flow}`, { revision: 1, draft: { description: "For everything we sign", template_id: kind, steps } });
    await api(admin, "POST", `/workflow-templates/${flow}/publish`, { revision: 2 });
    await openTab(admin, "Templates");
    await openItem(admin, contract);
    await admin.getByLabel("Suggested workflow").selectOption({ label: release });
    await admin.getByRole("button", { name: "Publish" }).click();
    await admin.getByRole("dialog").getByRole("button", { name: "Publish" }).click();
    await expect(admin.getByText("Published.", { exact: true })).toBeVisible();
    await expect(admin.getByLabel("Suggested workflow").locator("option:checked")).toHaveText(release);
  });

  const title = `Lease ${run}`;
  await test.step("upload and start", async () => {
    await openTab(admin, "Documents");
    await open(admin, admin.getByRole("link", { name: "Upload documents" }), "Upload documents");
    await admin.getByLabel("Files").setInputFiles({ name: "lease.txt", mimeType: "text/plain", buffer: Buffer.from("Our lease") });
    await admin.getByLabel("Title", { exact: true }).fill(title);
    await admin.getByLabel("Template").selectOption({ label: contract });
    await admin.getByRole("button", { name: "Upload", exact: true }).click();
    await expect(admin.getByText("1 of 1 finished.")).toBeVisible({ timeout: 40_000 });
    await openTab(admin, "Documents");
    await openItem(admin, title);
    // The template has already chosen it.
    await expect(slip(admin).getByLabel("Workflow").locator("option:checked")).toHaveText(release);
    await expect(slip(admin).getByText("For everything we sign")).toBeVisible();
    await slip(admin).getByRole("button", { name: "Start" }).click();
    await expect(slip(admin).getByText("Bob Test")).toContainText("has not answered yet");
    await expect(slip(admin).locator("[aria-current=step]")).toContainText("Legal check");
  });
  const paper = admin.url();

  await test.step("nobody changes it meanwhile", async () => {
    await expect(admin.getByText("only tags and sharing can be changed")).toBeVisible();
    await expect(summary(admin, "Add a new version")).toHaveCount(0);
    await expect(admin.getByRole("button", { name: "Move to trash" })).toHaveCount(0);
    await expect(summary(admin, "Tags")).toBeVisible();
    await openTab(admin, "Documents");
    await expect(row(admin, title)).toContainText("In a workflow");
  });

  await test.step("sent back with a reason, and corrected", async () => {
    await lawyer.goto(address(tenant));
    await expect(lawyer.getByRole("heading", { name: "Waiting for you" })).toBeVisible();
    await open(lawyer, row(lawyer, "Approve: Legal check").getByRole("link", { name: title }), title);
    const task = lawyer.getByRole("region", { name: "Approve: Legal check" });
    await expect(task.getByRole("button", { name: "Reject" })).toHaveCount(0); // the workflow does not offer it
    await task.getByRole("button", { name: "Send back" }).click();
    expect(await task.getByLabel("Comment").first().evaluate((field: HTMLTextAreaElement) => field.validationMessage)).toContain("Say why");
    await task.getByLabel("Comment").first().fill("Page 2 is missing");
    await task.getByRole("button", { name: "Send back" }).click();
    await expect(lawyer.getByText("You have sent it back.")).toBeVisible();
    await expect(lawyer.getByText("Nothing waits for you.")).toBeVisible();

    await openTab(admin, "Tasks");
    await expect(row(admin, title)).toContainText("Correct the document");
    await openItem(admin, title);
    await expect(slip(admin).getByText("Page 2 is missing")).toBeVisible();
    await summary(admin, "Add a new version").click();
    await admin.getByLabel("File", { exact: true }).setInputFiles({ name: "lease 2.txt", mimeType: "text/plain", buffer: Buffer.from("Our lease, page 2") });
    await admin.getByRole("button", { name: "Add version" }).click();
    await expect(admin.getByRole("link", { name: "Version 2", exact: true })).toBeVisible({ timeout: 40_000 });
    await admin.getByRole("button", { name: "Corrections are finished" }).click();
    await expect(slip(admin).locator("[aria-current=step]")).toContainText("Legal check");
    await expect(admin.getByRole("region", { name: "Correct the document" })).toHaveCount(0);
  });

  await test.step("somebody is away, and gives a task on", async () => {
    // The second step asks Cleo, but only if the document is confidential.
    await openTab(boss, "Tasks");
    await choose(boss, bob, "Deputy");
    const today = await boss.evaluate(() => new Date().toLocaleDateString("sv"));
    await boss.getByLabel("First day away").fill("2026-01-01");
    await boss.getByLabel("Last day away").fill(`${Number(today.slice(0, 4)) + 1}-01-01`);
    await boss.getByRole("button", { name: "Save absence" }).click();
    await expect(row(boss, "Bob Test")).toContainText("gets new tasks from");
    await openTab(admin, "People");
    await admin.getByLabel("Name or email address").fill(cleo);
    await admin.getByRole("button", { name: "Search" }).click();
    await open(admin, row(admin, cleo).getByRole("link", { name: /^Absence/ }), `Absence of Cleo Test${run}`);
    await expect(row(admin, "Bob Test")).toBeVisible();
    await admin.getByRole("button", { name: /^Remove/ }).click();
    await expect(row(admin, "Bob Test")).toHaveCount(0);

    await openTab(lawyer, "Tasks");
    await openItem(lawyer, title);
    await summary(lawyer, "Give this task to somebody else").click();
    await choose(lawyer, cleo, "Who does it instead");
    await lawyer.getByRole("button", { name: "Give the task" }).click();
    await expect(lawyer.getByText("Somebody else has the task now.")).toBeVisible();
    await lawyer.goto(paper); // whoever has answered something sees the document until the end
    await expect(slip(lawyer).getByText("Cleo Test")).toContainText("instead of Bob");
    await expect(lawyer.getByRole("region", { name: "Approve: Legal check" })).toHaveCount(0);
  });

  await test.step("approved, with a history that tells everything", async () => {
    await openTab(boss, "Tasks");
    await expect(row(boss, title)).toContainText("instead of Bob");
    await openItem(boss, title);
    await boss.getByRole("button", { name: "Approve", exact: true }).click();
    await expect(boss.getByText("You have approved it.")).toBeVisible();
    await boss.goto(paper);
    await expect(boss.getByRole("heading", { name: "This does not exist" })).toBeVisible(); // nothing more to do for them

    await admin.goto(paper);
    await expect(row(admin, release)).toContainText("Approved");
    await expect(summary(admin, "Title and description")).toBeVisible();
    await open(admin, slip(admin).getByRole("link", { name: release }), release);
    for (const text of ["Ada", "sent the document back in “Legal check”", "Page 2 is missing", "finished the corrections", "gave their task in “Legal check” to Cleo", "Cleo Test", "“Otherwise”", "approved, version 2 of the document"]) {
      await expect(admin.locator("section").filter({ has: admin.getByRole("heading", { name: "History" }) })).toContainText(text);
    }
  });

  await test.step("those who look after workflows step in", async () => {
    await admin.goto(paper);
    await summary(admin, "Start a workflow").click();
    await slip(admin).getByRole("button", { name: "Start" }).click();
    await expect(slip(admin).locator("[aria-current=step]")).toBeVisible();
    await openTab(admin, "Workflows");
    await open(admin, row(admin, title).getByRole("link", { name: title }), release);
    await summary(admin, "Add a person to “Legal check”").click();
    await choose(admin, cleo);
    await admin.getByRole("button", { name: "Add", exact: true }).click();
    await expect(admin.getByText(/added Cleo/)).toBeVisible();
    await summary(admin, "Cancel this workflow").click();
    await admin.getByLabel("Why").fill("Started by mistake");
    await admin.getByRole("button", { name: "Cancel the workflow" }).click();
    await expect(admin.getByText("cancelled the workflow.")).toBeVisible();
    await expect(admin.getByText("Started by mistake")).toBeVisible();
    await expect(admin.getByRole("heading", { name: "Step in" })).toHaveCount(0);
    await lawyer.goto(`${address(tenant)}/workflows`);
    await expect(lawyer.getByText("You do not have permission to look after workflows.")).toBeVisible();
  });

  await test.step("on a phone", async () => {
    await admin.setViewportSize({ width: 390, height: 800 });
    const narrow = async () => expect(await admin.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await narrow();
    await admin.goto(paper);
    await narrow();
    await openTab(admin, "Tasks");
    await narrow();
  });
  await Promise.all([admin, lawyer, boss].map((page) => page.close()));
});
