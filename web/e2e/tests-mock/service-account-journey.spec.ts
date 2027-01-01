import { expect, test } from "@playwright/test";
import { loginToProject } from "./support/mock";

const SERVICE_ACCOUNT_NAME = "journey-sa";

test("create a ServiceAccount, bind it to a role, and log out", async ({ page }) => {
  await loginToProject(page);

  await page.getByRole("link", { name: "Service Accounts" }).click();
  await page.getByRole("button", { name: "Create service account" }).click();
  const createDialog = page.getByRole("dialog");
  await createDialog.getByLabel("Name", { exact: true }).fill(SERVICE_ACCOUNT_NAME);
  await createDialog.getByRole("button", { name: "Create", exact: true }).click();

  // Credentials are shown once, in a dialog that discards them on close.
  const secretDialog = page.getByRole("dialog", { name: "Client credentials" });
  await expect(secretDialog.getByText("Client ID")).toBeVisible();
  await secretDialog.getByRole("button", { name: "Close" }).first().click();
  await expect(secretDialog).toBeHidden();
  await expect(page.locator("table tbody tr", { hasText: SERVICE_ACCOUNT_NAME })).toBeVisible();

  await page.getByRole("link", { name: "Role Bindings" }).click();
  await page.getByRole("button", { name: "Create role binding" }).click();
  const bindingDialog = page.getByRole("dialog");
  await bindingDialog.getByRole("combobox", { name: "Principal type" }).click();
  await page.getByRole("option", { name: "Service Account" }).click();
  await bindingDialog.getByRole("combobox", { name: "Principal", exact: true }).click();
  await page.getByRole("option", { name: SERVICE_ACCOUNT_NAME }).click();
  await bindingDialog.getByRole("combobox", { name: "Role", exact: true }).click();
  // Role names are generated; take whichever comes first and check the row shows it.
  const firstRole = page.getByRole("option").first();
  const roleName = ((await firstRole.textContent()) ?? "").trim();
  expect(roleName).not.toBe("");
  await firstRole.click();
  await bindingDialog.getByRole("button", { name: "Create", exact: true }).click();

  const bindingRow = page.locator("table tbody tr", { hasText: SERVICE_ACCOUNT_NAME });
  await expect(bindingRow).toBeVisible();
  await expect(bindingRow).toContainText(roleName);

  const rpInitiatedLogout = page.waitForRequest((req) => req.url().includes("/oauth2/sessions/logout"));
  await page.getByRole("button", { name: "Account" }).click();
  await page.getByRole("menuitem", { name: "Logout" }).click();
  await rpInitiatedLogout;
});
