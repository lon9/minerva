import { test, expect } from "@playwright/test";
import { GOOGLE_MOCK_EMAIL } from "./support/mock-idp";
import { createProject, openFixtureOrganization, openProject, projectRowById, type Fixtures } from "./support/console";

test("login, create a Project, and see the creator granted Owner on the Role Bindings screen", async ({
  page,
  request,
}) => {
  const fixturesResponse = await request.get("/__e2e_fixtures__");
  expect(fixturesResponse.ok()).toBe(true);
  const fixtures = (await fixturesResponse.json()) as Fixtures;

  // Step 1: login and open the fixture Organization (Organization Service is
  // mandatory scope for a Project, ADR-0058) - must match
  // e2e/web_console_test.go's webConsoleE2EOrganizationName exactly, the real
  // Organization that harness seeds via CreateOrganization with this
  // session's own logged-in principal as its owner member. It comes from the
  // URL (/o/:org), so ProjectList's "Create" button has the organizationId it
  // requires.
  await openFixtureOrganization(page);

  // Step 2: create a Project. Project Service's CreateProject has no
  // permission check of its own (ADR-0020: nothing to check yet for a
  // brand-new project_id) - any authenticated principal may create one.
  const projectName = `e2e-project-${Date.now()}`;
  await createProject(page, projectName);

  const projectRow = page.locator("table tbody tr", { hasText: projectName });
  await expect(projectRow).toBeVisible({ timeout: 10_000 });
  const createdProjectId = (await projectRow.locator("td").nth(1).innerText()).trim();

  // Step 3: open the just-created Project.
  await openProject(page, createdProjectId);

  // Step 4: Role Bindings screen of that Project, and confirm Project
  // Service's CreateProject granted this session's own user the real "owner"
  // role (fixtures.ownerRoleId) on it - not just that some RoleBinding exists.
  await page.getByRole("link", { name: "Role Bindings" }).click();

  // Table cells show resolved display names, not raw ids
  // (role-bindings.tsx's principalName()/roleNameById lookups) - GOOGLE_MOCK_EMAIL
  // is what userNameById resolves this session's own userId to, and is
  // just as unique an identifier of "this exact user" as the raw id would
  // be (both are 1:1 with the same principalId).
  const ownerBindingRow = page.locator("table tbody tr", { hasText: GOOGLE_MOCK_EMAIL });
  await expect(ownerBindingRow).toBeVisible({ timeout: 10_000 });
  await expect(ownerBindingRow).toContainText("User");
  await expect(ownerBindingRow).toContainText(fixtures.ownerRoleName);
});

test("login, delete a Project behind the ID confirmation, see it pending deletion, and restore it", async ({
  page,
}) => {
  // Step 1: login and open the fixture Organization, same as the create-Project flow.
  await openFixtureOrganization(page);

  // Step 2: create the Project this test will delete.
  const projectName = `e2e-delete-${Date.now()}`;
  await createProject(page, projectName);
  const createdRow = page.locator("table tbody tr", { hasText: projectName });
  await expect(createdRow).toBeVisible({ timeout: 10_000 });
  const projectId = (await createdRow.locator("td").nth(1).innerText()).trim();
  expect(projectId).not.toBe("");
  // Re-anchor on the exact ID cell so the row stays addressable after the
  // name-based lookup above stops being unique (e.g. a pending-deletion badge).
  const projectRow = projectRowById(page, projectId);

  // Step 3: the confirm button stays disabled until the exact project name is typed
  // (ConfirmDialog in project-list.tsx), so a wrong value must not delete anything.
  await projectRow.getByRole("button", { name: /^Actions for / }).click();
  await page.getByRole("menuitem", { name: "Delete" }).click();
  const dialog = page.getByRole("alertdialog");
  const confirmDelete = dialog.getByRole("button", { name: "Delete project" });
  await dialog.getByLabel(/Type the project name/).fill("not-the-project-name");
  await expect(confirmDelete).toBeDisabled();
  await dialog.getByLabel(/Type the project name/).fill(projectName);
  await expect(confirmDelete).toBeEnabled();
  await confirmDelete.click();

  // Step 4: a soft delete - the row stays, badged with the UTC restore deadline
  // (Project.grace_period_expires_at), and offers Restore instead of Delete.
  await expect(projectRow).toContainText(/Pending deletion \(restorable until [A-Z][a-z]{2} \d{1,2}, \d{4} UTC\)/, {
    timeout: 10_000,
  });
  await projectRow.getByRole("button", { name: /^Actions for / }).click();
  await expect(page.getByRole("menuitem", { name: "Delete" })).toHaveCount(0);

  // Step 5: restoring within the grace period returns it to ACTIVE.
  await page.getByRole("menuitem", { name: "Restore" }).click();
  await expect(projectRow).not.toContainText("Pending deletion", { timeout: 10_000 });
  await expect(projectRow.getByRole("link")).toBeVisible();
});

test("a copied Project URL opens the same page for someone who is not signed in yet", async ({
  page,
  browser,
  request,
}) => {
  const fixturesResponse = await request.get("/__e2e_fixtures__");
  expect(fixturesResponse.ok()).toBe(true);
  const fixtures = (await fixturesResponse.json()) as Fixtures;

  // Step 1: the sender opens a page deep inside the Project and copies its URL.
  await openFixtureOrganization(page);
  await openProject(page, fixtures.projectId);
  await page.getByRole("link", { name: "Service Accounts" }).click();
  await expect(page.getByRole("heading", { name: "Service Accounts" })).toBeVisible();
  const sharedUrl = page.url();
  expect(sharedUrl).toMatch(/\/o\/[^/]+-[0-9a-f-]{36}\/p\/[^/]+-[0-9a-f-]{36}\/iam\/service-accounts$/);

  // Step 2: a recipient with a brand-new browser profile (no localStorage, no
  // session) opens it. RequireAuth keeps the path through the login round trip,
  // so they land on the very same page - nothing about the scope came from
  // the sender's stored selection.
  const recipient = await browser.newContext();
  const recipientPage = await recipient.newPage();
  await recipientPage.goto(sharedUrl);
  await expect(recipientPage.getByRole("heading", { name: "Service Accounts" })).toBeVisible({ timeout: 30_000 });
  expect(recipientPage.url()).toBe(sharedUrl);
  await expect(recipientPage.getByRole("navigation", { name: "Current scope" })).toContainText("e2e-web-console-org");

  // Step 3: the readable part of the link is cosmetic. A stale name is replaced
  // by the canonical one in place, keeping the id that actually resolves it.
  const staleUrl = sharedUrl.replace(/\/o\/[^/]+(-[0-9a-f-]{36})\//, "/o/old-name$1/");
  expect(staleUrl).not.toBe(sharedUrl);
  await recipientPage.goto(staleUrl);
  await expect(recipientPage.getByRole("heading", { name: "Service Accounts" })).toBeVisible();
  await expect(recipientPage).toHaveURL(sharedUrl);

  // Step 4: an id that names nothing is a dedicated 404, not a blank page.
  const missingProject = sharedUrl.replace(/\/p\/[^/]+\//, "/p/ghost-00000000-0000-4000-8000-000000000000/");
  await recipientPage.goto(missingProject);
  await expect(recipientPage.getByRole("heading", { name: /not found|access denied/i })).toBeVisible();

  await recipient.close();
});
