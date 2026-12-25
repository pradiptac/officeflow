import { expect, test } from "@playwright/test";
import { accept, address, choose, command, openItem, openTab, row, run, tab } from "./helpers";

test("an administrator builds an organization and gives limited rights", async ({ browser }) => {
  command("docker", "compose", "run", "--rm", "-T", "tenantctl", "create", "smoke-ui", "Smoke UI", `admin-${run}@smoke-ui.example`);
  const admin = await accept(browser, "smoke-ui", `admin-${run}@smoke-ui.example`, "Ada");
  const bobMail = `bob-${run}@smoke-ui.example`;
  const [company, sales] = [`Company ${run}`, `Sales ${run}`];

  await test.step("invite a person", async () => {
    await openTab(admin, "People");
    await admin.getByLabel("Email address", { exact: true }).fill(bobMail);
    await admin.getByRole("button", { name: "Send invitation" }).click();
    await expect(admin.getByText("Invitation sent.")).toBeVisible();
    await admin.getByLabel("Name or email address").fill(`bob-${run}`);
    await admin.getByRole("main").getByRole("button", { name: "Search" }).click();
    await expect(row(admin, bobMail)).toContainText("Invited");
  });
  const bob = await accept(browser, "smoke-ui", bobMail, "Bob");

  await test.step("departments with a manager", async () => {
    await openTab(admin, "Departments");
    await admin.getByLabel("Name").fill(company);
    await admin.getByRole("button", { name: "Add department" }).click();
    await expect(admin.getByRole("link", { name: company })).toBeVisible();
    await expect(admin.getByLabel("Name")).toHaveValue("");
    await openItem(admin, company);
    await admin.getByLabel("Code in document numbers").fill("CO1");
    await admin.getByRole("button", { name: "Save name" }).click();
    await expect(admin.getByText("Saved. A new code")).toBeVisible();
    await admin.reload();
    await expect(admin.getByLabel("Code in document numbers")).toHaveValue("CO1");
    await openTab(admin, "Departments");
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
    await bob.goto(`${address("smoke-ui")}/roles`);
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
    await bob.goto(`${address("smoke-ui")}/storage`);
    await expect(bob.getByText("You do not have permission to see the storage.")).toBeVisible();
  });

  await test.step("how documents are numbered", async () => {
    await expect(tab(bob, "Settings")).toHaveCount(0);
    await bob.goto(`${address("smoke-ui")}/settings`);
    await expect(bob.getByText("You do not have permission to change settings.")).toBeVisible();
    await openTab(admin, "Settings");
    await admin.getByLabel("Company code").fill(`C${run}`);
    await admin.getByLabel("Format").fill("{company}-{financial_year}");
    await admin.getByRole("button", { name: "Save settings" }).click();
    await expect(admin.getByText("The number format needs {sequence}")).toBeVisible();
    await admin.getByLabel("Format").fill("{company}-{financial_year}-{sequence}");
    await admin.getByLabel("Financial year starts in").selectOption("January");
    await admin.getByLabel("Time zone").selectOption("Asia/Kolkata");
    await admin.getByLabel("Main language").selectOption("Hindi");
    await admin.getByLabel("Second language").selectOption("Hindi");
    await admin.getByRole("button", { name: "Save settings" }).click();
    await expect(admin.getByText("Choose each language for scanned pages only once.")).toBeVisible();
    await admin.getByLabel("Second language").selectOption("English");
    await admin.getByRole("button", { name: "Save settings" }).click();
    await expect(admin.getByText("Settings saved.")).toBeVisible();
    await expect(admin.getByText(new RegExp(`^C${run}-20\\d\\d-000001$`))).toBeVisible();
    await admin.reload();
    await expect(admin.getByLabel("Financial year starts in")).toHaveValue("1");
    await expect(admin.getByLabel("Main language")).toHaveValue("hin");
    await expect(admin.getByLabel("Second language")).toHaveValue("eng");
    await expect(admin.getByLabel("Third language")).toHaveValue("");
  });

  await test.step("a problem is explained and nothing is lost", async () => {
    await openTab(admin, "Departments");
    await openItem(admin, company);
    await admin.getByRole("button", { name: "Delete department" }).click();
    await admin.getByRole("dialog").getByRole("button", { name: "Delete department" }).click();
    await expect(admin.getByRole("dialog").getByText("Move or remove its documents")).toBeVisible();
    await admin.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();
  });

  await test.step("a disabled person is out at once", async () => {
    await openTab(admin, "People");
    await admin.getByLabel("Name or email address").fill(bobMail);
    await admin.getByRole("main").getByRole("button", { name: "Search" }).click();
    await row(admin, bobMail).getByRole("button", { name: "Disable" }).click();
    await expect(admin.getByRole("dialog").getByRole("button", { name: "Cancel" })).toBeFocused();
    await admin.getByRole("dialog").getByRole("button", { name: "Disable" }).click();
    await expect(row(admin, bobMail)).toContainText("Disabled");
    await bob.goto(`${address("smoke-ui")}/people`);
    await expect(bob.getByRole("heading", { name: "Sign in to your documents" })).toBeVisible();
  });
  await admin.close();
  await bob.close();
});
