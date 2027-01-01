import { expect, test, type Page } from "@playwright/test";
import { envBaseUrl, expectNoAxeViolations, loginToProject, setTheme, settle, THEMES } from "./support/mock";

// State fixtures (failure, permission denied, many rows, empty) for the
// screens that matter most when something is wrong. The mock controller keeps
// its state in the page, so a state is set after login and the screen is then
// opened by client-side navigation (a reload would reset it).
const STATES = ["error", "denied", "many", "empty"] as const;
type State = (typeof STATES)[number];

const LIST_APPLICATIONS = "paas.application.v1.ApplicationService/ListApplications";
const LIST_BUILDS = "paas.build.v1.BuildService/ListBuilds";
const LIST_SERVICE_ACCOUNTS = "paas.iam.v1.IamAdminService/ListServiceAccounts";

const VIEWPORTS = [
  { label: "desktop", size: { width: 1280, height: 800 } },
  { label: "tablet", size: { width: 768, height: 1024 } },
  { label: "mobile", size: { width: 390, height: 844 } },
] as const;

async function openWithState(page: Page, key: string, state: State, to: string): Promise<void> {
  await page.evaluate(([k, s]) => window.__minervaMock?.setState(k, s), [key, state] as const);
  await page.evaluate((target) => {
    window.history.pushState({}, "", target);
    window.dispatchEvent(new PopStateEvent("popstate"));
  }, to);
  await settle(page);
  // A retrying failed query keeps a skeleton up for a while; wait it out.
  await expect(page.locator('[aria-busy="true"], .animate-pulse')).toHaveCount(0, { timeout: 30_000 });
}

/** The page must not scroll sideways: the DES-UX-06 symptom (cards pushed off-screen). */
export async function expectNoHorizontalOverflow(page: Page, label: string): Promise<void> {
  // The content scrolls inside <main>, so the document alone never shows its overflow.
  const overflow = await page.evaluate(() =>
    Math.max(...[document.documentElement, document.querySelector("main")].map((el) => (el ? el.scrollWidth - el.clientWidth : 0))),
  );
  expect(overflow, `${label} scrolls horizontally by ${overflow}px`).toBeLessThanOrEqual(0);
}

// The detail screens a user opens when something is wrong.
const DETAILS = [
  { kind: "applications", get: "paas.application.v1.ApplicationService/GetApplication" },
  { kind: "functions", get: "paas.function.v1.FunctionService/GetFunction" },
  { kind: "databases", get: "paas.database.v1.DatabaseService/GetDatabase" },
] as const;

for (const theme of THEMES) {
  for (const { label, size } of VIEWPORTS) {
    for (const state of STATES) {
      test(`${theme} ${label}: Applications list in the ${state} state has no axe violations or overflow`, async ({ page }) => {
        test.setTimeout(120_000);
        await page.setViewportSize(size);
        await setTheme(page, theme);
        const envUrl = await envBaseUrl(page, await loginToProject(page));
        await openWithState(page, LIST_APPLICATIONS, state, `${new URL(envUrl).pathname}/applications`);
        if (state === "error" || state === "denied") {
          // The failed query is retried before the error is shown.
          await expect(page.getByRole("main").getByRole("alert")).toBeVisible({ timeout: 30_000 });
          // A retry button is the signal of a transient failure; a denial must not offer one (DES-UX-02).
          await expect(page.getByRole("main").getByRole("button", { name: "Retry" })).toHaveCount(state === "error" ? 1 : 0);
        }
        await expectNoAxeViolations(page, `${theme} ${label} applications ${state}`);
        await expectNoHorizontalOverflow(page, `${label} applications ${state}`);
      });
    }

    test(`${theme} ${label}: Builds and ServiceAccounts lists with many rows have no axe violations or overflow`, async ({ page }) => {
      test.setTimeout(120_000);
      await page.setViewportSize(size);
      await setTheme(page, theme);
      const projectUrl = await loginToProject(page);
      const envPath = new URL(await envBaseUrl(page, projectUrl)).pathname;
      await openWithState(page, LIST_BUILDS, "many", `${envPath}/builds`);
      await expectNoAxeViolations(page, `${theme} ${label} builds many`);
      await expectNoHorizontalOverflow(page, `${label} builds many`);
      await openWithState(page, LIST_SERVICE_ACCOUNTS, "many", `${new URL(projectUrl).pathname}/iam/service-accounts`);
      await expectNoAxeViolations(page, `${theme} ${label} service accounts many`);
      await expectNoHorizontalOverflow(page, `${label} service accounts many`);
    });

    test(`${theme} ${label}: detail screens in the error and denied states have no axe violations or overflow`, async ({ page }) => {
      test.setTimeout(240_000);
      await page.setViewportSize(size);
      await setTheme(page, theme);
      const envPath = new URL(await envBaseUrl(page, await loginToProject(page))).pathname;

      for (const { kind, get } of DETAILS) {
        // Each state opens another row: a row already read would be served from the cache.
        for (const [row, state] of (["error", "denied"] as const).entries()) {
          await openWithState(page, get, "ok", `${envPath}/${kind}`);
          await settle(page, { expectRows: true });
          const href = await page.locator("table tbody tr").nth(row).getByRole("link").first().getAttribute("href");
          await openWithState(page, get, state, new URL(href ?? "", page.url()).pathname);
          const name = `${theme} ${label} ${kind} detail ${state}`;
          await expect(page.getByRole("main").getByRole("alert").first(), `${name} announces nothing`).toBeVisible({ timeout: 30_000 });
          await expect(page.getByRole("main").getByRole("button", { name: "Retry" })).toHaveCount(state === "error" ? 1 : 0);
          await expectNoAxeViolations(page, name);
          await expectNoHorizontalOverflow(page, name);
        }
      }
    });
  }
}
