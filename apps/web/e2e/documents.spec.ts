import { expect, test, type Locator, type Page } from "@playwright/test";
import { accept, address, choose, email, inbox, open, openItem, openTab, pdf, png, prepare, row, run } from "./helpers";

// The tenant of scripts/smoke.py: it has storage.
const tenant = "smoke-a";

const file = (name: string, content: string | Buffer) => ({ name: `${run} ${name}`, mimeType: "application/octet-stream", buffer: Buffer.from(content) });
const summary = (page: Page, text: string) => page.locator("summary").filter({ hasText: text });
const uploadPage = async (page: Page) => {
  await openTab(page, "Documents");
  await open(page, page.getByRole("link", { name: "Upload documents" }), "Upload documents");
};
const finished = (page: Page, text: string) => expect(page.getByText(text)).toBeVisible({ timeout: 40_000 });
const frameText = (frame: Locator) => frame.contentFrame().locator("body");

test("documents from upload to trash", async ({ browser }) => {
  test.setTimeout(150_000);
  const [adaMail, bobMail, cleoMail, sales] = [`ada-${run}@smoke-a.example`, `bob-${run}@smoke-a.example`, `cleo-${run}@smoke-a.example`, `Sales ${run}`];
  await prepare(tenant, adaMail);
  const ada = await accept(browser, tenant, adaMail, "Ada");
  await openTab(ada, "People");
  for (const mail of [bobMail, cleoMail]) {
    await ada.getByLabel("Email address", { exact: true }).fill(mail);
    await ada.getByRole("button", { name: "Send invitation" }).click();
    await expect(row(ada, mail)).toBeVisible();
  }
  const bob = await accept(browser, tenant, bobMail, "Bob");
  const cleo = await accept(browser, tenant, cleoMail, "Cleo");
  await openTab(ada, "Departments");
  await ada.getByLabel("Name", { exact: true }).fill(sales);
  await ada.getByLabel("Code in document numbers").fill("SAL");
  await ada.getByRole("button", { name: "Add department" }).click();
  await openItem(ada, sales);
  await choose(ada, bobMail);
  await ada.getByRole("button", { name: "Add member" }).click();
  await expect(row(ada, bobMail)).toBeVisible();

  await test.step("upload several files, one after a broken connection", async () => {
    await uploadPage(ada);
    await ada.getByRole("combobox", { name: "Department" }).selectOption({ label: sales });
    await ada.getByLabel("Files").setInputFiles([file("plan.pdf", pdf("Our plan")), file("photo.png", png()), file("notes.txt", "Grüße, <b>not bold</b>"), file("page.html", "<html><script>alert(1)</script></html>")]);
    let broken = 0;
    await ada.route("**/uploads/*/content", (route) => (broken++ === 0 ? route.abort() : route.continue()));
    await ada.getByRole("button", { name: "Upload", exact: true }).click();
    await ada.getByRole("button", { name: /^Try again/ }).click({ timeout: 20_000 });
    await finished(ada, "4 of 4 finished.");
    await expect(row(ada, "plan.pdf")).toContainText(/SMOKE-A\/SAL\/20\d\d\/\d{6}/);
  });

  await test.step("one file with its own title", async () => {
    await ada.getByLabel("Files").setInputFiles(file("scan0001.txt", "x"));
    await expect(ada.getByLabel("Title", { exact: true })).toHaveValue(`${run} scan0001`);
    await ada.getByLabel("Title", { exact: true }).fill(`Contract ${run}`);
    await ada.getByRole("combobox", { name: "Department" }).selectOption("");
    await ada.getByRole("button", { name: "Upload", exact: true }).click();
    await finished(ada, "5 of 5 finished.");
  });

  await test.step("malware is refused and mentioned again later", async () => {
    // The test virus of the EICAR, in two parts so that no scanner stops this file.
    await ada.getByLabel("Files").setInputFiles(file("bad.txt", "X5O!P%@AP[4\\PZX54(P^)7CC)7}$EICAR-STANDARD-" + "ANTIVIRUS-TEST-FILE!$H+H*"));
    await ada.getByRole("button", { name: "Upload", exact: true }).click();
    await finished(ada, "5 of 6 finished, 1 not accepted.");
    await expect(row(ada, "bad.txt")).toContainText("it contains malware");
    await ada.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Start" }).click();
    await expect(row(ada, "bad.txt")).toContainText("it contains malware");
    await expect(row(ada, `Contract ${run}`)).toBeVisible();
  });

  await test.step("find documents by place and text", async () => {
    await openTab(ada, "Documents");
    await ada.getByRole("navigation", { name: "Places" }).getByRole("link", { name: sales }).click();
    await expect(ada.getByRole("heading", { name: sales })).toBeVisible();
    await expect(ada.locator("section[aria-labelledby=place]").getByRole("listitem")).toHaveCount(4);
    await ada.getByLabel("Title or number").fill(`${run} PLAN`);
    await ada.getByRole("button", { name: "Search here" }).click();
    await expect(ada.locator("section[aria-labelledby=place]").getByRole("listitem")).toHaveCount(1);
  });

  await test.step("folders: make, fill, open and search", async () => {
    await openTab(ada, "Documents");
    await ada.getByRole("navigation", { name: "Places" }).getByRole("link", { name: sales }).click();
    await expect(ada.getByRole("heading", { name: sales })).toBeVisible();
    await summary(ada, "New folder").click();
    await ada.getByLabel("Name", { exact: true }).fill("Offers");
    await ada.getByRole("button", { name: "Create folder" }).click();
    await ada.getByRole("list", { name: "Folders" }).getByRole("link", { name: "Offers" }).click();
    await expect(ada.getByRole("heading", { name: `${sales} / Offers` })).toBeVisible();
    await expect(ada.getByText("There are no documents here that you can see.")).toBeVisible();
    await summary(ada, "New folder inside this one").click();
    await ada.getByRole("group").filter({ hasText: "New folder inside" }).getByLabel("Name").fill("2026");
    await ada.getByRole("button", { name: "Create folder" }).click();
    await expect(ada.getByRole("link", { name: "2026" })).toBeVisible();

    await ada.getByRole("link", { name: sales }).first().click();
    await ada.getByRole("checkbox", { name: `Choose ${run} photo` }).check();
    await ada.getByRole("checkbox", { name: `Choose ${run} notes` }).check();
    await ada.getByRole("group", { name: "Move" }).getByRole("combobox", { name: "Folder", exact: true }).selectOption({ label: "Offers / 2026" });
    await ada.getByRole("button", { name: "Move 2 documents" }).click();
    await expect(ada.getByText("2 moved.")).toBeVisible();
    await expect(row(ada, `${run} photo`)).toContainText("/ 2026");
    await ada.getByRole("link", { name: "Not in a folder" }).click();
    await expect(ada.getByRole("heading", { name: `${sales} / Not in a folder` })).toBeVisible();
    await expect(row(ada, "photo")).toHaveCount(0);
    await expect(row(ada, "plan")).toHaveCount(1);

    await ada.getByRole("link", { name: sales }).first().click();
    await ada.getByRole("link", { name: "Offers", exact: true }).click();
    await ada.getByRole("link", { name: "Search in this folder" }).click();
    await expect(ada.getByRole("combobox", { name: "Folder", exact: true })).toContainText("Offers / 2026");
    await expect(async () => {
      await ada.reload();
      await expect(row(ada, `${run} photo`)).toBeVisible({ timeout: 2_000 });
    }).toPass({ timeout: 30_000 });

    // Its page says where it is, and takes it out again.
    await openItem(ada, `${run} photo`);
    await expect(ada.getByLabel("Details")).toContainText("Offers / 2026");
    await summary(ada, "Folder").click();
    await expect(ada.getByRole("combobox", { name: "Folder", exact: true })).toContainText("Offers / 2026");
    await ada.getByRole("combobox", { name: "Folder", exact: true }).selectOption({ label: "Not in a folder" });
    await ada.getByRole("button", { name: "Move", exact: true }).click();
    await expect(ada.getByLabel("Details")).not.toContainText("Offers");

    // A folder with something in it stays.
    await ada.goto(address(tenant) + "/documents");
    await ada.getByRole("navigation", { name: "Places" }).getByRole("link", { name: sales }).click();
    await ada.getByRole("link", { name: "Offers", exact: true }).click();
    await ada.getByRole("link", { name: "2026", exact: true }).click();
    await expect(ada.getByRole("heading", { name: `${sales} / Offers / 2026` })).toBeVisible();
    await summary(ada, "Rename, move or delete").click();
    await ada.getByRole("button", { name: "Delete folder" }).click();
    await ada.getByRole("dialog").getByRole("button", { name: "Delete folder" }).click();
    await expect(ada.getByRole("dialog").getByRole("alert")).toContainText("Move its folders and documents first.");
    await ada.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();

    // Upload right into it.
    await ada.getByRole("link", { name: "Upload documents" }).click();
    await expect(ada.getByRole("combobox", { name: "Folder", exact: true })).toContainText("Offers / 2026");
    await ada.getByLabel("Files").setInputFiles(file("offer.txt", "An offer"));
    await ada.getByRole("button", { name: "Upload", exact: true }).click();
    await finished(ada, "1 of 1 finished.");
    await ada.goBack();
    await ada.reload();
    await expect(row(ada, `${run} offer`)).toBeVisible();
    expect(await ada.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  });

  await test.step("a colleague of the department sees it, but changes nothing", async () => {
    await openTab(bob, "Documents");
    await expect(bob.getByRole("link", { name: "Upload documents" })).toHaveCount(0);
    await expect(row(bob, `Contract ${run}`)).toHaveCount(0);
    await openItem(bob, `${run} plan`);
    await expect(bob.getByRole("heading", { name: "Change" })).toHaveCount(0);
    const [download] = await Promise.all([bob.waitForEvent("download"), bob.getByRole("link", { name: "Download", exact: true }).click()]);
    expect(download.suggestedFilename()).toBe(`${run} plan.pdf`);
  });

  await test.step("previews", async () => {
    const answers: string[] = [];
    bob.on("response", (r) => r.url().endsWith("/preview") && answers.push(`${r.status()} ${r.headers()["content-type"]}`));
    await bob.reload();
    await expect(bob.locator("iframe")).toBeVisible();
    await expect.poll(() => answers).toContain("200 application/pdf");
    await openTab(bob, "Documents");
    await openItem(bob, `${run} photo`);
    await expect.poll(() => bob.getByRole("img").evaluate((image: HTMLImageElement) => image.naturalWidth)).toBe(40);
    await openTab(bob, "Documents");
    await openItem(bob, `${run} notes`);
    await expect(frameText(bob.locator("iframe"))).toHaveText("Grüße, <b>not bold</b>");
    await openTab(bob, "Documents");
    await openItem(bob, `${run} page`);
    await expect(bob.getByText("There is no preview for this type of file.")).toBeVisible();
  });

  await openTab(ada, "Documents");
  await openItem(ada, `${run} plan`);
  const plan = ada.url();

  await test.step("two people change it at the same time", async () => {
    const second = await ada.context().newPage();
    await second.goto(plan);
    for (const [page, title] of [[ada, `Plan A ${run}`], [second, `Plan B ${run}`]] as const) {
      await summary(page, "Title and description").click();
      await page.getByLabel("Title", { exact: true }).fill(title);
      await page.getByRole("textbox", { name: "Description" }).fill("First line\nsecond line");
      await page.getByRole("button", { name: "Save", exact: true }).click();
    }
    await expect(ada.getByRole("heading", { name: `Plan A ${run}` })).toBeVisible();
    await expect(second.getByText("Somebody else has changed this document.")).toBeVisible();
    await second.close();
    await ada.getByRole("textbox", { name: "Description" }).fill("");
    await ada.getByRole("button", { name: "Save", exact: true }).click();
    await expect(ada.getByLabel("Details").getByText("second line")).toHaveCount(0);
  });

  await test.step("a new version", async () => {
    await summary(ada, "Add a new version").click();
    await ada.getByLabel("File", { exact: true }).setInputFiles(file("plan v2.txt", "Version two"));
    await ada.getByLabel("What has changed").fill("Prices corrected");
    await ada.getByRole("button", { name: "Add version" }).click();
    await expect(row(ada, "Prices corrected")).toContainText("Current", { timeout: 40_000 });
    await expect(frameText(ada.locator("iframe"))).toHaveText("Version two");
    await ada.getByRole("link", { name: "Version 1", exact: true }).click();
    await expect(ada.getByText("This is version 1, not the current one.")).toBeVisible();
    await expect(ada.getByLabel("Details")).toContainText("plan.pdf");
  });

  await test.step("confidential, then handed over", async () => {
    await ada.goto(plan);
    await summary(ada, "Department and who can see it").click();
    await ada.getByLabel("Seen by").selectOption("confidential");
    await ada.getByRole("button", { name: "Save access" }).click();
    await expect(ada.getByLabel("Details")).toContainText("Confidential");
    await bob.goto(plan);
    await expect(bob.getByRole("heading", { name: "This does not exist" })).toBeVisible();
    await summary(ada, "Give it to another owner").click();
    await choose(ada, bobMail, "New owner");
    await ada.getByRole("button", { name: "Change owner" }).click();
    await expect(ada.getByLabel("Details")).toContainText("Bob");
  });

  await test.step("the new owner adds a version without another permission", async () => {
    await bob.goto(plan);
    await summary(bob, "Add a new version").click();
    await bob.getByLabel("File", { exact: true }).setInputFiles(file("plan v3.txt", "Version three"));
    await bob.getByRole("button", { name: "Add version" }).click();
    await expect(bob.getByRole("link", { name: "Version 3", exact: true })).toBeVisible({ timeout: 40_000 });
  });

  await test.step("share, use the share and stop sharing", async () => {
    await ada.goto(plan); // an administrator still sees everything
    await expect(ada.getByText("Not shared with anyone.")).toBeVisible();
    await summary(bob, "Share this document").click();
    await expect(bob.getByRole("heading", { name: "Shared with" })).toBeVisible();
    await choose(bob, cleoMail);
    await bob.getByRole("button", { name: "Share", exact: true }).click();
    await expect(row(bob, "Cleo")).toContainText("Can download");
    await open(cleo, inbox(cleo), "Messages");
    await expect(row(cleo, "Shared with you by Bob")).toContainText("New");
    await openTab(cleo, "Documents");
    await cleo.getByRole("link", { name: "Shared with me" }).click();
    await openItem(cleo, `Plan A ${run}`);
    await expect(cleo.getByRole("link", { name: "Download", exact: true })).toBeVisible();
    await expect(cleo.locator("summary")).toHaveCount(0);

    // Sharing again changes what Cleo may do.
    await choose(bob, cleoMail);
    await bob.getByLabel("What they can do").selectOption({ label: "Download it, change title and description, and add versions" });
    await bob.getByRole("button", { name: "Share", exact: true }).click();
    await expect(row(bob, "Cleo")).toHaveCount(1);
    await expect(row(bob, "Cleo")).toContainText("Can edit");
    await cleo.reload();
    await expect(summary(cleo, "Add a new version")).toBeVisible();
    await expect(cleo.getByRole("heading", { name: "Shared with" })).toHaveCount(0);

    await row(bob, "Cleo").getByRole("button", { name: "Stop sharing" }).click();
    await bob.getByRole("dialog").getByRole("button", { name: "Stop sharing" }).click();
    await expect(bob.getByText("Not shared with anyone.")).toBeVisible();
    await cleo.reload();
    await expect(cleo.getByRole("heading", { name: "This does not exist" })).toBeVisible();
    await open(cleo, inbox(cleo), "Messages");
    await expect(row(cleo, "(not any more)")).not.toContainText("New");

    await bob.getByLabel("Share with").selectOption("a department");
    await bob.getByLabel("Members of").selectOption({ label: sales });
    await bob.getByRole("button", { name: "Share", exact: true }).click();
    await expect(row(bob, `Members of ${sales}`)).toBeVisible();
  });

  await test.step("comments, and who may write them", async () => {
    const comments = (page: Page) => page.getByRole("region", { name: "Comments" });
    await bob.getByLabel("Share with").selectOption("a person");
    await choose(bob, cleoMail);
    await bob.getByLabel("They can also write comments").uncheck();
    await bob.getByRole("button", { name: "Share", exact: true }).click();
    await expect(row(bob, "Cleo")).toContainText("without writing comments");
    await comments(bob).getByLabel("Write a comment").fill("Is page 2 right?\nPlease look.");
    await comments(bob).getByRole("button", { name: "Add comment" }).click();
    await expect(comments(bob).getByRole("listitem")).toContainText("Is page 2 right?\nPlease look.");
    await cleo.goto(plan);
    await expect(comments(cleo).getByRole("listitem")).toContainText(/Bob.*about version 3/);
    await expect(comments(cleo).getByRole("textbox")).toHaveCount(0);

    // Sharing again lets Cleo write, and Bob learns about it.
    await choose(bob, cleoMail);
    await expect(bob.getByLabel("They can also write comments")).toBeChecked();
    await bob.getByRole("button", { name: "Share", exact: true }).click();
    await expect(row(bob, "Shared by").filter({ hasText: "Cleo" })).not.toContainText("without writing comments");
    await cleo.reload();
    await comments(cleo).getByLabel("Write a comment").fill("It is <b>wrong</b>");
    await comments(cleo).getByRole("button", { name: "Add comment" }).click();
    await expect(comments(cleo).getByRole("listitem").first()).toContainText("It is <b>wrong</b>");
    expect(await email(browser, bobMail, "New comment")).not.toContain("wrong");
    await open(bob, inbox(bob), "Messages");
    await expect(row(bob, "Comment by Cleo")).toContainText("New");
    await bob.getByRole("link", { name: `Plan A ${run}` }).click();
    await expect(bob).toHaveURL(/#comments$/);

    await comments(bob).getByRole("listitem").filter({ hasText: "Cleo" }).getByRole("button", { name: "Remove" }).click();
    await bob.getByRole("dialog").getByRole("button", { name: "Remove" }).click();
    await expect(comments(bob).getByRole("listitem").first()).toContainText("Removed by Bob");
    await cleo.reload();
    await expect(comments(cleo).getByRole("listitem").first()).toContainText("Removed by Bob");
    await expect(comments(cleo).getByRole("button", { name: "Remove" })).toHaveCount(0);
    await open(bob, inbox(bob), "Messages");
    await expect(row(bob, "Comments (removed)")).not.toContainText("New");
    await bob.goto(plan);
  });

  await test.step("trash and restore", async () => {
    await bob.getByRole("button", { name: "Move to trash" }).click();
    await bob.getByRole("dialog").getByRole("button", { name: "Move to trash" }).click();
    await expect(bob.getByRole("heading", { name: "Documents", level: 1 })).toBeVisible();
    await expect(row(bob, `Plan A ${run}`)).toHaveCount(0);
    await bob.getByRole("link", { name: "Trash" }).click();
    await openItem(bob, `Plan A ${run}`);
    await expect(bob.locator("iframe")).toHaveCount(0);
    await bob.getByRole("button", { name: "Restore" }).click();
    await expect(bob.getByRole("heading", { name: "Versions" })).toBeVisible();
  });

  await test.step("on a phone", async () => {
    await bob.setViewportSize({ width: 390, height: 800 });
    await openTab(bob, "Documents");
    await expect(bob.getByRole("navigation", { name: "Main" })).toBeHidden();
    await expect(bob.getByRole("link", { name: "My documents" })).toBeHidden();
    await bob.getByRole("button", { name: "Choose a place" }).click();
    await bob.getByRole("link", { name: "My documents" }).click();
    await expect(bob.getByRole("heading", { name: "My documents" })).toBeVisible();
    await openItem(bob, `Plan A ${run}`);
    expect(await bob.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  });
  await ada.close();
  await bob.close();
});
