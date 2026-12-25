import { expect, test, type Locator, type Page } from "@playwright/test";
import { deflateSync, crc32 } from "node:zlib";
import { accept, choose, command, open, openItem, openTab, row, run } from "./helpers";

// The tenant of scripts/smoke.py: it has storage.
const tenant = "smoke-a";

/** A PDF with one line of text. */
function pdf(text: string) {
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
function png() {
  const chunk = (type: string, data: Buffer) => {
    const [length, body, sum] = [Buffer.alloc(4), Buffer.concat([Buffer.from(type), data]), Buffer.alloc(4)];
    length.writeUInt32BE(data.length);
    sum.writeUInt32BE(crc32(body));
    return Buffer.concat([length, body, sum]);
  };
  const header = Buffer.from([0, 0, 0, 40, 0, 0, 0, 30, 8, 0, 0, 0, 0]);
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk("IHDR", header), chunk("IDAT", deflateSync(Buffer.alloc(30 * 41, 90))), chunk("IEND", Buffer.alloc(0))]);
}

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
  command("scripts/files.sh", "add", tenant, `Company ${tenant}`, adaMail);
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
    await expect(row(bob, "Cleo")).toContainText("Can view");
    await openTab(cleo, "Documents");
    await cleo.getByRole("link", { name: "Shared with me" }).click();
    await openItem(cleo, `Plan A ${run}`);
    await expect(cleo.getByRole("link", { name: "Download", exact: true })).toBeVisible();
    await expect(cleo.locator("summary")).toHaveCount(0);

    // Sharing again changes what Cleo may do.
    await choose(bob, cleoMail);
    await bob.getByLabel("Can also change").check();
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

    await bob.getByLabel("Share with").selectOption("a department");
    await bob.getByLabel("Members of").selectOption({ label: sales });
    await bob.getByRole("button", { name: "Share", exact: true }).click();
    await expect(row(bob, `Members of ${sales}`)).toBeVisible();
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
