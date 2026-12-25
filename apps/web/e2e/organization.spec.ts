import { execFileSync } from "node:child_process";
import { randomBytes } from "node:crypto";
import { expect, test, type Browser, type Locator, type Page } from "@playwright/test";

const run = Date.now(); // new people and names each time, so the test can be repeated
const password = `Test-${randomBytes(12).toString("hex")}`; // used only for people of this run
const tenant = "http://smoke-ui.localhost:8080";

function tenantctl(...args: string[]) {
  execFileSync("docker", ["compose", "run", "--rm", "-T", "tenantctl", ...args], { cwd: "../..", stdio: "pipe" });
}

/** Opens the invitation from the mail and signs in for the first time. */
async function accept(browser: Browser, email: string, first: string): Promise<Page> {
  const page = await (await browser.newContext()).newPage();
  const problems: string[] = [];
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && /Content Security|hydrat/i.test(m.text()) && problems.push(m.text()));
  page.on("close", () => expect(problems).toEqual([]));

  await page.goto("http://mail.localhost:8080");
  let link = "";
  await expect(async () => {
    link = await page.evaluate(async (to) => {
      const { messages } = await (await fetch(`/api/v1/search?query=${encodeURIComponent(`to:"${to}"`)}`)).json();
      const mail = await (await fetch(`/api/v1/message/${messages[0].ID}`)).json();
      return mail.Text.match(/http:\/\/\S+/)[0];
    }, email);
  }).toPass({ timeout: 15_000 });
  await page.goto(link);
  await page.getByRole("link", { name: "proceed" }).click();
  await page.locator("#password-new").fill(password);
  await page.locator("#password-confirm").fill(password);
  await page.locator("[type=submit]").first().click();

  await page.goto(tenant);
  await page.getByRole("link", { name: "Sign in" }).click();
  if (await page.locator("#username").count()) {
    await page.locator("#username").fill(email);
    await page.locator("#password").fill(password);
    await page.locator("[type=submit]").first().click();
  }
  await page.locator("#firstName").fill(first);
  await page.locator("#lastName").fill(`Test${run}`);
  await page.locator("[type=submit]").first().click();
  await expect(page.getByRole("heading", { name: `Welcome, ${first} Test${run}` })).toBeVisible();
  return page;
}

async function choose(page: Page, person: string) {
  const field = page.getByLabel("Person", { exact: true });
  await field.fill(person);
  await expect(page.locator(`datalist option[value="${person}"]`)).toBeAttached();
}

const tab = (page: Page, name: string) => page.getByRole("navigation", { name: "Main" }).getByRole("link", { name });

/** Follows a link and waits for its page: the previous one may have fields with the same names. */
async function open(page: Page, link: Locator, heading: string) {
  await link.click();
  await expect(page.getByRole("heading", { name: heading, level: 1, exact: true })).toBeVisible();
}
const openTab = (page: Page, name: string) => open(page, tab(page, name), name);
const openItem = (page: Page, name: string) => open(page, page.getByRole("main").getByRole("link", { name, exact: true }), name);

const row = (page: Page, text: string) => page.getByRole("main").getByRole("listitem").filter({ hasText: text });

test("an administrator builds an organization and gives limited rights", async ({ browser }) => {
  tenantctl("create", "smoke-ui", "Smoke UI", `admin-${run}@smoke-ui.example`);
  const admin = await accept(browser, `admin-${run}@smoke-ui.example`, "Ada");
  const bobMail = `bob-${run}@smoke-ui.example`;
  const [company, sales] = [`Company ${run}`, `Sales ${run}`];

  await test.step("invite a person", async () => {
    await openTab(admin, "People");
    await admin.getByLabel("Email address", { exact: true }).fill(bobMail);
    await admin.getByRole("button", { name: "Send invitation" }).click();
    await expect(admin.getByText("Invitation sent.")).toBeVisible();
    await admin.getByLabel("Name or email address").fill(`bob-${run}`);
    await admin.getByRole("button", { name: "Search" }).click();
    await expect(row(admin, bobMail)).toContainText("Invited");
  });
  const bob = await accept(browser, bobMail, "Bob");

  await test.step("departments with a manager", async () => {
    await openTab(admin, "Departments");
    await admin.getByLabel("Name").fill(company);
    await admin.getByRole("button", { name: "Add department" }).click();
    await expect(admin.getByRole("link", { name: company })).toBeVisible();
    await expect(admin.getByLabel("Name")).toHaveValue("");
    await admin.getByLabel("Name").fill(company);
    await admin.getByRole("button", { name: "Add department" }).click();
    await expect(admin.getByText("There is already a department with this name")).toBeVisible();
    await admin.getByLabel("Name").fill(sales);
    await admin.getByLabel("Below").selectOption({ label: company });
    await admin.getByRole("button", { name: "Add department" }).click();
    await openItem(admin, sales);
    await choose(admin, bobMail);
    await admin.getByLabel("Manages this department").check();
    await admin.getByRole("button", { name: "Add member" }).click();
    await expect(row(admin, bobMail)).toContainText("Manager");
  });

  await test.step("the manager sees only what works for a manager", async () => {
    await expect(tab(bob, "Roles")).toHaveCount(0);
    await openTab(bob, "People");
    await expect(bob.getByRole("button", { name: "Send invitation" })).toHaveCount(0);
    await openTab(bob, "Departments");
    await openItem(bob, company);
    await expect(bob.getByRole("button", { name: "Save name" })).toHaveCount(0);
    await openTab(bob, "Departments");
    await openItem(bob, sales);
    await bob.getByLabel("Name", { exact: true }).fill(`${sales} North`);
    await bob.getByRole("button", { name: "Save name" }).click();
    await expect(bob.getByRole("heading", { name: `${sales} North` })).toBeVisible();
    await bob.goto(`${tenant}/roles`);
    await expect(bob.getByText("You do not have permission to see roles.")).toBeVisible();
  });

  await test.step("a role for a group", async () => {
    await openTab(admin, "Groups");
    await admin.getByLabel("Name").fill(`Helpers ${run}`);
    await admin.getByRole("button", { name: "Add group" }).click();
    await openItem(admin, `Helpers ${run}`);
    await choose(admin, bobMail);
    await admin.getByRole("button", { name: "Add member" }).click();
    await expect(row(admin, bobMail)).toBeVisible();
    await openTab(admin, "Roles");
    await admin.getByLabel("Name", { exact: true }).fill(`Host ${run}`);
    await admin.getByLabel("Invite, disable and enable people").check();
    await admin.getByRole("button", { name: "Add role" }).click();
    await openItem(admin, `Host ${run}`);
    await admin.getByLabel("Give it to").selectOption("group");
    await admin.getByRole("combobox", { name: "Group", exact: true }).selectOption(`Helpers ${run}`);
    await admin.getByLabel("Last day").fill("2099-12-31");
    await admin.getByRole("button", { name: "Give role" }).click();
    await expect(row(admin, `Group Helpers ${run}`)).toContainText("2099");
    await openTab(bob, "People");
    await expect(bob.getByRole("button", { name: "Send invitation" })).toBeVisible();
    await row(admin, `Group Helpers ${run}`).getByRole("button", { name: "Take back" }).click();
    await admin.getByRole("dialog").getByRole("button", { name: "Take back" }).click();
    await expect(admin.getByText("Nobody has this role yet.")).toBeVisible();
  });

  await test.step("storage only for administrators", async () => {
    await openTab(admin, "Storage");
    await expect(admin.getByText("cannot store files yet")).toBeVisible();
    await expect(tab(bob, "Storage")).toHaveCount(0);
    await bob.goto(`${tenant}/storage`);
    await expect(bob.getByText("You do not have permission to see the storage.")).toBeVisible();
  });

  await test.step("a problem is explained and nothing is lost", async () => {
    await openTab(admin, "Departments");
    await openItem(admin, company);
    await admin.getByRole("button", { name: "Delete department" }).click();
    await admin.getByRole("dialog").getByRole("button", { name: "Delete department" }).click();
    await expect(admin.getByRole("dialog").getByText("Move or remove its departments")).toBeVisible();
    await admin.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();
  });

  await test.step("a disabled person is out at once", async () => {
    await openTab(admin, "People");
    await admin.getByLabel("Name or email address").fill(bobMail);
    await admin.getByRole("button", { name: "Search" }).click();
    await row(admin, bobMail).getByRole("button", { name: "Disable" }).click();
    await expect(admin.getByRole("dialog").getByRole("button", { name: "Cancel" })).toBeFocused();
    await admin.getByRole("dialog").getByRole("button", { name: "Disable" }).click();
    await expect(row(admin, bobMail)).toContainText("Disabled");
    await bob.goto(`${tenant}/people`);
    await expect(bob.getByRole("heading", { name: "Sign in to your documents" })).toBeVisible();
  });
  await admin.close();
  await bob.close();
});
