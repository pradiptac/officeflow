import { expect, test, type Page } from "@playwright/test";
import { accept, address, choose, command, email, open, openItem, openTab, row, run } from "./helpers";

// The tenant of scripts/smoke.py: it has storage.
const tenant = "smoke-a";
const mail = (name: string) => `${name}-w${run}@smoke-a.example`;
const [ada, bob, cleo] = [mail("ada"), mail("bob"), mail("cleo")];
const [contract, release] = [`Contract ${run}`, `Release ${run}`];

const summary = (page: Page, text: string) => page.locator("summary").filter({ hasText: text });
const inbox = (page: Page) => page.getByRole("banner").getByRole("link", { name: /^Messages/ });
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
  const [plan, settings] = [admin.getByRole("region", { name: "Plan" }), admin.locator("section[aria-labelledby=settings]")];

  await test.step("a workflow and the template that suggests it", async () => {
    const kind = (await api(admin, "POST", "/document-templates", { name: contract })).id;
    await api(admin, "POST", `/document-templates/${kind}/publish`, { revision: 1 });
    await openTab(admin, "Workflows");
    await open(admin, admin.getByRole("link", { name: "Build workflows" }), "Build workflows");
    await admin.getByLabel("Name").fill(release);
    await admin.getByRole("button", { name: "Add workflow" }).click();
    await openItem(admin, release);
    await admin.getByLabel("Description (optional)").fill("For everything we sign");
    await admin.getByLabel("For which documents").selectOption({ label: `Only with the template ${contract}` });

    // Each new step opens its settings with the name ready to be typed.
    await plan.getByRole("button", { name: "Add a step", exact: true }).click();
    await expect(settings.getByLabel("Name of the step")).toBeFocused();
    await admin.keyboard.type("Legal check");
    await choose(admin, bob);
    await settings.getByRole("checkbox", { name: /reject/ }).uncheck();
    await settings.getByLabel("Days to answer (optional)").fill("3");
    const law = plan.getByRole("button", { name: /^Legal check/ });
    await expect(law).toContainText(`Asks Bob Test${run}`);
    await expect(law).toContainText("Can be sent back to the author");

    await plan.getByRole("button", { name: "Add a step", exact: true }).click();
    await admin.keyboard.type("Visibility");
    await settings.getByLabel("What happens").selectOption({ label: "Choice: depends on the document" });
    const first = settings.getByRole("group", { name: "Way 1" });
    await first.getByLabel("Name of way 1").fill("Confidential");
    await admin.getByRole("button", { name: "Save draft" }).click(); // the condition is missing
    await expect(admin.getByText("“Visibility” is not finished: Complete the conditions of “Confidential”.")).toBeVisible();
    await first.getByLabel("What counts").selectOption({ label: "Who can see the document" });

    const secret = plan.getByRole("group", { name: "Confidential" });
    await expect(secret).toContainText("The document is confidential");
    await secret.getByRole("button", { name: "Add a step" }).click();
    await admin.keyboard.type("Signature");
    await expect(plan.getByRole("button", { name: /^Signature/ })).toContainText("Not finished");
    await choose(admin, cleo);
    await settings.getByLabel("Send it back to").selectOption({ label: "The step “Legal check”" });
    await expect(plan.getByText("Not finished")).toHaveCount(0);
    await admin.getByRole("button", { name: "Save draft" }).click();
    await expect(admin.getByText("Draft saved.")).toBeVisible();
    await expect(settings.getByLabel("Name of the step")).toHaveValue("Signature"); // it stays open

    // A step that is moved can no longer be a place to send back to.
    await law.click();
    await expect(settings.getByRole("heading", { name: "Legal check" })).toBeFocused();
    await settings.getByRole("button", { name: "Move down" }).click();
    await expect(plan.getByRole("button", { name: /^Signature/ })).toContainText("Not finished");
    await settings.getByRole("button", { name: "Move up" }).click();
    await expect(plan.getByText("Not finished")).toHaveCount(0);
    await settings.getByRole("button", { name: "Close" }).click();
    await expect(law).toBeFocused();
    await admin.setViewportSize({ width: 390, height: 800 });
    expect(await admin.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await admin.setViewportSize({ width: 1280, height: 720 });

    await admin.getByRole("button", { name: "Publish" }).click();
    await admin.getByRole("dialog").getByRole("button", { name: "Publish" }).click();
    await expect(admin.getByText("Published.", { exact: true })).toBeVisible();
    await open(admin, admin.getByRole("link", { name: "Version 1" }), `${release}, version 1`);
    await expect(admin.getByRole("main")).toContainText(`Asks Cleo Test${run}`);
    await expect(admin.getByRole("main")).toContainText("Can be sent back to “Legal check” or rejected");
    await expect(admin.getByRole("button", { name: /^Add a step/ })).toHaveCount(0);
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

  await test.step("Bob learns about it, here and by email", async () => {
    await lawyer.goto(address(tenant));
    await expect(inbox(lawyer)).toHaveText("Messages 1 new");
    await open(lawyer, inbox(lawyer), "Messages");
    await expect(row(lawyer, title)).toContainText("Approve: Legal check");
    await expect(row(lawyer, title)).toContainText("New");
    const text = await email(browser, bob, title);
    expect(text).toContain("Step: Legal check");
    await lawyer.goto(text.match(/http:\/\/\S+\/documents\/\S+/)![0]);
    await expect(lawyer.getByRole("region", { name: "Approve: Legal check" })).toBeVisible();
    await expect(inbox(lawyer)).toHaveText("Messages"); // read, because he has opened the document
    await open(lawyer, inbox(lawyer), "Messages");
    await expect(row(lawyer, title).getByText("New", { exact: true })).toHaveCount(0);
    await lawyer.getByRole("checkbox", { name: /has ended/ }).uncheck();
    await lawyer.getByRole("button", { name: "Save" }).click();
    await expect(lawyer.getByText("Saved.")).toBeVisible();
    await lawyer.reload();
    await expect(lawyer.getByRole("checkbox", { name: /has ended/ })).not.toBeChecked();
    await expect(lawyer.getByRole("checkbox", { name: /something to do/ })).toBeChecked();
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
    await boss.reload();
    await open(boss, inbox(boss), "Messages");
    await expect(row(boss, title)).toContainText(`Approve: Legal check, given to you by Bob Test${run}`);
    await openTab(boss, "Tasks");
    await expect(row(boss, title)).toContainText("instead of Bob");
    await openItem(boss, title);
    await boss.getByRole("button", { name: "Approve", exact: true }).click();
    await expect(boss.getByText("You have approved it.")).toBeVisible();
    await boss.goto(paper);
    await expect(boss.getByRole("heading", { name: "This does not exist" })).toBeVisible(); // nothing more to do for them

    await openTab(admin, "Documents");
    await admin.reload();
    await expect(inbox(admin)).toContainText("new");
    await open(admin, inbox(admin), "Messages");
    await expect(row(admin, "The workflow has ended: approved")).toContainText(title);
    await admin.getByRole("button", { name: /^Mark all as read/ }).click();
    await expect(inbox(admin)).toHaveText("Messages");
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
    await lawyer.goto(`${address(tenant)}/workflows/build`); // leads back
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
    await open(admin, inbox(admin), "Messages");
    await narrow();
  });
  await Promise.all([admin, lawyer, boss].map((page) => page.close()));
});
