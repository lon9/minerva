import { expect, test, type Page } from "@playwright/test";
import { OPERATOR_PAGES } from "../tests/support/operator";
import { CONSOLE_URL, OPERATOR_URL } from "../playwright.mock.config";

// Fails the test if the page logs a console error or throws.
function collectErrors(page: Page): string[] {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
  page.on("console", (m) => {
    if (m.type() === "error") errors.push(`console: ${m.text()}`);
  });
  return errors;
}

test("console: login through the mock IdP lists Organizations then Projects", async ({ page }) => {
  const errors = collectErrors(page);
  await page.goto(`${CONSOLE_URL}/`);
  await expect(page.getByRole("heading", { name: "Organizations" })).toBeVisible({ timeout: 30_000 });
  await page.locator("table tbody tr").first().getByRole("link").first().click();
  await expect(page.getByRole("heading", { name: "Projects" })).toBeVisible();
  expect(errors).toEqual([]);
});

for (const { path, name } of OPERATOR_PAGES) {
  test(`operator: ${name} renders without console errors`, async ({ page }) => {
    const errors = collectErrors(page);
    await page.goto(`${OPERATOR_URL}${path}`);
    await expect(page.getByRole("main")).toBeVisible({ timeout: 30_000 });
    // Not "networkidle": the notification bell holds a streaming RPC open.
    await page.waitForTimeout(1_000);
    expect(errors).toEqual([]);
  });
}

// Phase 2e: drive the environment-gate screens through the mock controller.
const LIST_ENVIRONMENTS = "paas.project.v1.ProjectService/ListEnvironments";

test("console: a Project without Environments shows the environment gate", async ({ page }) => {
  const errors = collectErrors(page);
  await page.goto(`${CONSOLE_URL}/`);
  await expect(page.getByRole("heading", { name: "Organizations" })).toBeVisible({ timeout: 30_000 });
  await page.locator("table tbody tr").first().getByRole("link").first().click();
  await expect(page.getByRole("heading", { name: "Projects" })).toBeVisible();
  await page.locator("table tbody tr").first().getByRole("link").first().click();
  await expect(page).toHaveURL(/\/p\/[^/]+/);
  // Wait for the Project page to finish rendering: navigating while its initial
  // route/redirect is still settling lets that settle override our pushState.
  await expect(page.getByRole("heading", { name: "Dashboard", level: 1 })).toBeVisible();

  await page.evaluate((key) => window.__minervaMock?.setState(key, "empty"), LIST_ENVIRONMENTS);
  const base = new URL(page.url()).pathname.replace(/\/$/, "");
  // Client-side navigation keeps the page (and the controller state) alive.
  await page.evaluate((to) => {
    window.history.pushState({}, "", to);
    window.dispatchEvent(new PopStateEvent("popstate"));
  }, `${base}/no-environment/applications`);

  await expect(page.getByRole("status")).toContainText(/Environment/i);
  await expect(page.getByRole("link", { name: /Environments/i }).first()).toBeVisible();
  expect(errors).toEqual([]);
});
