import { expect, test, type Page } from "@playwright/test";
import { envBaseUrl, loginToProject, settle } from "./support/mock";

const APPLICATION_NAME = "journey-app";

async function createApplication(page: Page, envUrl: string): Promise<void> {
  await page.goto(`${envUrl}/applications`);
  await expect(page.getByRole("heading", { name: "Applications" })).toBeVisible();
  await page.getByRole("button", { name: /^Create/ }).first().click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("textbox").nth(0).fill(APPLICATION_NAME);
  await dialog.getByRole("textbox").nth(1).fill(APPLICATION_NAME);
  await dialog.getByRole("button", { name: "Create" }).click();
}

async function expectDetailAndLogs(page: Page): Promise<void> {
  await expect(page).toHaveURL(/\/applications\/[^/]+$/);
  await expect(page.getByRole("heading", { name: APPLICATION_NAME })).toBeVisible();
  await page.getByRole("link", { name: "Logs" }).click();
  await expect(page).toHaveURL(/\/logs$/);
  await expect(page.getByText("server listening on :8080")).toBeVisible();
}

test("creating an Application lands on its detail page and shows its logs", async ({ page }) => {
  const projectUrl = await loginToProject(page);
  const envUrl = await envBaseUrl(page, projectUrl);

  await createApplication(page, envUrl);

  await expectDetailAndLogs(page);
});

test("a newly created Environment goes through Application creation to the Application logs", async ({ page }) => {
  const projectUrl = await loginToProject(page);
  await page.goto(`${projectUrl}/environments`);
  await settle(page, { expectRows: true });

  const environmentName = "journey-env";
  await page.getByRole("button", { name: /^Create/ }).first().click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("textbox").first().fill(environmentName);
  await dialog.getByRole("button", { name: "Create" }).click();
  await expect(dialog).toBeHidden();
  const row = page.locator("table tbody tr", { hasText: environmentName });
  await expect(row).toBeVisible();
  const href = await row.getByRole("link").first().getAttribute("href");
  const envUrl = new URL(href ?? "", page.url()).toString().match(/^.*\/e\/[^/]+/)?.[0];
  expect(envUrl, "created environment base URL").toBeTruthy();

  await createApplication(page, envUrl ?? "");

  await expectDetailAndLogs(page);
});
