import { expect, type Page } from "@playwright/test";

/** Must match e2e/web_console_test.go's webConsoleE2EOrganizationName. */
export const ORGANIZATION_NAME = "e2e-web-console-org";

export interface Fixtures {
  projectId: string;
  roleId: string;
  roleName: string;
  ownerRoleId: string;
  ownerRoleName: string;
}

/**
 * Signs in and opens the fixture Organization's Projects page. "/" has no
 * remembered scope in a fresh browser, so it lands on the Organization picker
 * (ADR-0124); the chain through Hydra and the mock identity provider is
 * waited out by the web-first assertion.
 */
export async function openFixtureOrganization(page: Page): Promise<void> {
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Organizations" })).toBeVisible({ timeout: 30_000 });
  await page
    .locator("table tbody tr", { hasText: ORGANIZATION_NAME })
    .getByRole("link", { name: ORGANIZATION_NAME })
    .click();
  await expect(page.getByRole("heading", { name: "Projects" })).toBeVisible();
}

/** The Projects-page row whose ID cell is exactly `projectId`. */
export function projectRowById(page: Page, projectId: string) {
  return page.locator("table tbody tr").filter({ has: page.getByRole("cell", { name: projectId, exact: true }) });
}

/** Creates a Project through the Projects page's create dialog. */
export async function createProject(page: Page, name: string): Promise<void> {
  await page.getByRole("button", { name: "Create project" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Project name").fill(name);
  await dialog.getByRole("button", { name: "Create" }).click();
  await expect(dialog).toBeHidden();
}

/** Opens a Project's dashboard from the Projects page. */
export async function openProject(page: Page, projectId: string): Promise<void> {
  await projectRowById(page, projectId).getByRole("link").click();
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
}
