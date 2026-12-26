import { createHmac } from "node:crypto";
import { expect, test, type Page } from "@playwright/test";
import { accept, address, command, email, open, openItem, openTab, row, run } from "./helpers";

const password = `Test-${run}-operator`; // works only on this computer, for a person of this run

/** The six digits that an app shows for this secret, or the ones after them. */
function digits(secret: string, ahead = 0) {
  const time = Buffer.alloc(8);
  time.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30_000) + ahead));
  const mac = createHmac("sha1", secret).update(time).digest();
  return String((mac.readUInt32BE((mac.at(-1) ?? 0) & 15) & 0x7fffffff) % 1e6).padStart(6, "0");
}

async function reason(page: Page, text: string, button: string) {
  await page.getByLabel("Reason").fill(text);
  await page.getByRole("button", { name: button }).click();
}

test("an operator suspends an organization, lets it in again, and creates another one", async ({ page, browser }) => {
  test.setTimeout(150_000); // a file storage has to start
  const [olga, tenant, administrator] = [`olga-${run}@host.example`, "smoke-ops", `odo-${run}@ops.example`];
  command("docker", "compose", "run", "--rm", "-T", "tenantctl", "operator-add", olga);
  command("docker", "compose", "run", "--rm", "-T", "tenantctl", "create", tenant, `Company ${tenant}`, administrator);
  const odo = await accept(browser, tenant, administrator, "Odo");

  // The invitation asks for an app with codes and for a password.
  const link = /http:\/\/\S+/.exec(await email(browser, olga, "Update Your Account"))?.[0] ?? "";
  await page.goto(link);
  await page.getByRole("link", { name: "proceed" }).click();
  const secret = await page.locator("#totpSecret").inputValue();
  await page.locator("#totp").fill(digits(secret));
  await page.locator("[type=submit]").first().click();
  await page.locator("#password-new").fill(password);
  await page.locator("#password-confirm").fill(password);
  await page.locator("[type=submit]").first().click();

  await page.goto(address("platform"));
  await page.getByRole("link", { name: "Sign in" }).click();
  if (await page.locator("#username").count()) {
    await page.locator("#username").fill(olga);
    await page.locator("#password").fill(password);
    await page.locator("[type=submit]").first().click();
    await page.locator("#otp").fill(digits(secret, 1)); // each code works once
    await page.locator("[type=submit]").first().click();
  }
  await page.locator("#firstName").fill("Olga");
  await page.locator("#lastName").fill(`Test${run}`);
  await page.locator("[type=submit]").first().click();

  await expect(page.getByRole("heading", { name: "Organizations" })).toBeVisible();
  await page.getByLabel("Name").fill(tenant);
  await page.getByRole("button", { name: "Search" }).click();
  await expect(page).toHaveURL(/q=smoke-ops/);
  await openItem(page, `Company ${tenant}`);
  await expect(page.getByText("This organization has no file storage yet.")).toBeVisible();
  await reason(page, "Not paid", "Suspend organization");
  await expect(page.getByLabel("Suspension")).toContainText(`Olga Test${run}`);
  await expect(page.getByLabel("Suspension")).toContainText("Not paid");

  await odo.reload();
  await expect(odo.getByText("It is not in use at the moment.")).toBeVisible();
  await expect(odo.getByRole("link", { name: "Sign in" })).toHaveCount(0);

  await reason(page, "Paid", "Activate organization");
  await expect(page.getByLabel("Suspension")).toHaveCount(0);
  await expect(row(page, "activated an organization").first()).toContainText("Reason: Paid");
  await odo.reload();
  await expect(odo.getByRole("link", { name: "Sign in" })).toBeVisible();
  await odo.close();

  // A new organization, from the order to the first administrator.
  const [slug, mia] = [`smoke-${run.toString(36)}`, `mia-${run}@new.example`];
  await openTab(page, "Organizations");
  await open(page, page.getByRole("link", { name: "New organization" }), "New organization");
  await page.getByLabel("Name of the organization").fill(`New ${run}`);
  await page.getByLabel("Short name").fill("dev");
  await page.getByLabel("Email address").fill(`wrong-${run}@new.example`);
  await page.getByLabel("Storage in GB").fill("5");
  await page.getByRole("button", { name: "Create organization" }).click();
  await expect(page.getByText("Another organization has this short name already.")).toBeVisible();
  await page.getByLabel("Short name").fill(slug);
  await open(page, page.getByRole("button", { name: "Create organization" }), `New ${run}`);
  await expect(page.locator("[aria-current=step]")).toContainText("File storage"); // without loading the page again
  await expect(page.getByText(`No answer from the file storage at http://opencloud-${slug}:9200 yet.`)).toBeVisible();
  await page.getByLabel("Email address of the first administrator").fill(mia);
  await page.getByRole("button", { name: "Correct address" }).click();
  await expect(row(page, "went on with setting up").first()).toContainText("another address");
  command("scripts/files.sh", "pending");
  await page.getByRole("button", { name: "Try again now" }).click();
  await expect(page.getByRole("heading", { name: "First administrator" })).toBeVisible({ timeout: 60_000 });
  await expect(page.locator("#used")).toHaveText("0 bytes of 5 GB");
  await expect(page.getByRole("button", { name: "Send invitation again" })).toBeVisible({ timeout: 20_000 });
  await (await accept(browser, slug, mia, "Mia")).close();

  await page.getByLabel("Name of the organization").fill(`Renamed ${run}`);
  await page.getByRole("button", { name: "Save name" }).click();
  await expect(page.getByRole("heading", { name: `Renamed ${run}`, level: 1 })).toBeVisible();
  await expect(row(page, "renamed an organization")).toContainText(`Name: New ${run} → Renamed ${run}`);
  await openTab(page, "Health");
  await expect(page.getByRole("listitem").filter({ hasText: "prepares new organizations" })).toContainText("Works");

  await openTab(page, "Log");
  await expect(row(page, "suspended an organization").first()).toContainText(`Company ${tenant}`);
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("heading", { name: "Platform administration" })).toBeVisible();
  await page.goto(`${address("platform")}/platform/tenants`);
  await expect(page.getByRole("link", { name: "Sign in" })).toBeVisible();
});
