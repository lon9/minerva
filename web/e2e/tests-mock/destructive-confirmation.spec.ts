import { expect, test } from "@playwright/test";
import { envBaseUrl, loginToProject, settle } from "./support/mock";

// IMP-53 / IMP-54: destructive actions are confirmed, and a delete is confirmed by typing the name.

test("suspending an Application asks for confirmation first and can be cancelled", async ({ page }) => {
  const projectUrl = await loginToProject(page);
  const envUrl = await envBaseUrl(page, projectUrl);
  // The mock reports every boolean as true, so the Application would be suspended already.
  await page.evaluate(() =>
    window.__minervaMock?.override("paas.application.v1.ApplicationService/GetApplication", { suspended: false }),
  );
  // A reload would reset the override, so open the list by client-side navigation.
  await page.evaluate((target) => {
    window.history.pushState({}, "", target);
    window.dispatchEvent(new PopStateEvent("popstate"));
  }, `${new URL(envUrl).pathname}/applications`);
  await settle(page, { expectRows: true });
  await page.locator("table tbody tr").first().getByRole("link").first().click();
  await expect(page.getByRole("button", { name: "Suspend" })).toBeVisible();

  await page.getByRole("button", { name: "Suspend" }).click();
  const dialog = page.getByRole("alertdialog");
  await expect(dialog).toBeVisible();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByRole("button", { name: "Suspend" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Resume" })).toHaveCount(0);

  await page.getByRole("button", { name: "Suspend" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Suspend" }).click();
  await expect(page.getByRole("alertdialog")).toBeHidden();
});

test("deleting an Environment shows what goes with it and needs the name typed", async ({ page }) => {
  const projectUrl = await loginToProject(page);
  await page.goto(`${projectUrl}/environments`);
  await settle(page, { expectRows: true });

  const row = page.locator("table tbody tr").first();
  const name = ((await row.getByRole("link").first().textContent()) ?? "").trim();
  expect(name).not.toBe("");
  await row.getByRole("button", { name: /^Actions for/ }).click();
  await page.getByRole("menuitem", { name: /delete/i }).click();

  const dialog = page.getByRole("alertdialog");
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText(name);
  const confirm = dialog.getByRole("button", { name: /delete/i });
  await expect(confirm).toBeDisabled();
  await dialog.getByRole("textbox").fill("not-the-name");
  await expect(confirm).toBeDisabled();
  await dialog.getByRole("textbox").fill(name);
  await expect(confirm).toBeEnabled();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
});
