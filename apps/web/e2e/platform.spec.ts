import { createHmac } from "node:crypto";
import { expect, test, type Page } from "@playwright/test";
import { accept, address, command, email, openItem, openTab, row, run } from "./helpers";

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

test("an operator suspends an organization and lets it in again", async ({ page, browser }) => {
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

  await openTab(page, "Log");
  await expect(row(page, "suspended an organization").first()).toContainText(`Company ${tenant}`);
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("heading", { name: "Platform administration" })).toBeVisible();
  await page.goto(`${address("platform")}/platform/tenants`);
  await expect(page.getByRole("link", { name: "Sign in" })).toBeVisible();
});
