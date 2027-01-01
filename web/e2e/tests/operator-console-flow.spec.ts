import { test, expect, type APIRequestContext, type Page } from "@playwright/test";

// Must match e2e/web_console_operator_test.go's operatorConsoleE2EDefaultPort
// (MINERVA_E2E_OPERATOR_PORT overrides both sides).
const OPERATOR_URL = `http://127.0.0.1:${process.env.MINERVA_E2E_OPERATOR_PORT ?? "4181"}`;
// Must match e2e/web_console_operator_test.go's failedDeletionService: the
// service whose OnProjectDeleted the harness always answers FAILED.
const FAILED_SERVICE = "storage";

interface DeletingProject {
  id: string;
  name: string;
}

interface Fixtures {
  deletingProjects: DeletingProject[];
}

async function loadDeletingProject(request: APIRequestContext, name: string): Promise<DeletingProject> {
  const response = await request.get("/__e2e_fixtures__");
  expect(response.ok()).toBe(true);
  const fixtures = (await response.json()) as Fixtures;
  const found = fixtures.deletingProjects.find((p) => p.name === name);
  expect(found, `harness did not seed ${name}`).toBeDefined();
  return found as DeletingProject;
}

// Logs in to the Operator Console (its own origin and Hydra client; the
// browser's principal is a registered platform Operator, so RequireOperator's
// WhoAmI gate passes) and opens the failed Project's deletion detail with the
// FAILED task selected.
async function openFailedTask(page: Page, project: DeletingProject): Promise<void> {
  await page.goto(`${OPERATOR_URL}/`);
  await page.getByRole("link", { name: "Project Deletions" }).click({ timeout: 30_000 });
  await expect(page.getByRole("heading", { name: "Project Deletions" })).toBeVisible();

  // The list highlights a Project with a FAILED task and summarizes progress.
  const row = page.locator("table tbody tr", { hasText: project.name });
  await expect(row).toContainText("1 failed");
  await expect(row).toContainText("Deleting");

  await row.getByRole("link", { name: project.name }).click();
  await expect(page.getByRole("heading", { name: `Project deletion ${project.name}` })).toBeVisible();

  // The DAG shows the whole cascade; the ones before storage finished.
  await expect(page.getByTestId("dag-node-release")).toBeVisible();
  await expect(page.getByTestId("dag-node-iam")).toBeVisible();
  await page.getByTestId(`dag-node-${FAILED_SERVICE}`).click();
  const details = page.getByRole("region", { name: "Task details" });
  await expect(details.getByRole("heading", { name: FAILED_SERVICE })).toBeVisible();
  await expect(details).toContainText("Failed");
  await expect(details).toContainText(`${FAILED_SERVICE} is down`);
}

test("operator sees a FAILED deletion task and retries it", async ({ page, request }) => {
  const project = await loadDeletingProject(request, "e2e-deleting-retry");
  await openFailedTask(page, project);

  const details = page.getByRole("region", { name: "Task details" });
  await details.getByRole("button", { name: "Retry" }).click();

  // RetryProjectDeletionTask puts it back to PENDING; nothing drives the
  // harness's cascade afterwards, so it stays there, and Retry/Skip go away.
  await expect(details).toContainText("Pending", { timeout: 10_000 });
  await expect(details.getByRole("button", { name: "Retry" })).toHaveCount(0);
  await expect(details.getByRole("button", { name: "Skip" })).toHaveCount(0);
});

test("operator skips a FAILED deletion task only with a reason", async ({ page, request }) => {
  const project = await loadDeletingProject(request, "e2e-deleting-skip");
  await openFailedTask(page, project);

  const details = page.getByRole("region", { name: "Task details" });
  await details.getByRole("button", { name: "Skip" }).click();

  // Confirm stays disabled until a non-blank reason is typed.
  const confirm = page.getByRole("button", { name: "Confirm skip" });
  await expect(page.getByRole("heading", { name: `Skip ${FAILED_SERVICE}?` })).toBeVisible();
  await expect(confirm).toBeDisabled();
  await page.getByLabel("Reason").fill("   ");
  await expect(confirm).toBeDisabled();
  await page.getByLabel("Reason").fill("storage was decommissioned; nothing left to delete");
  await expect(confirm).toBeEnabled();
  await confirm.click();

  await expect(details).toContainText("Skipped", { timeout: 10_000 });
  await expect(details.getByRole("button", { name: "Skip" })).toHaveCount(0);
});
