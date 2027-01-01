import { expect, test, type Page } from "@playwright/test";
import { OPERATOR_PAGES } from "../tests/support/operator";
import { envBaseUrl, gotoOperatorPage, loginToProject, setTheme, THEMES } from "./support/mock";

// Visual baselines on the mock data. The generated data is deterministic, so
// nothing is masked: IDs, tables and timestamps are part of what is compared.
// Baselines are chromium-linux renders; regenerate them in the Playwright Docker
// image (see web/e2e/README.md), not on the host.
const SWEEP_TIMEOUT_MS = 180_000;
// The browser clock is frozen: the Usage range ("last 7 days") and relative
// ages ("309d") derive from the current time, so without this the baselines
// rot at every UTC midnight. Keep it equal to the date the baselines were made.
const FIXED_NOW = new Date("2026-11-05T12:00:00Z");

const VIEWPORTS = [
  { label: "desktop", size: { width: 1280, height: 800 } },
  // 768px is where the Environment switcher was hidden (DES-UX-06).
  { label: "tablet", size: { width: 768, height: 1024 } },
  { label: "mobile", size: { width: 390, height: 844 } },
] as const;

const PROJECT_PAGES = [
  { path: "", name: "dashboard" },
  { path: "/iam/service-accounts", name: "service-accounts" },
  { path: "/iam/roles", name: "roles" },
  { path: "/iam/groups", name: "groups" },
  { path: "/secrets", name: "secrets" },
  { path: "/audit", name: "audit" },
  { path: "/usage", name: "usage" },
  { path: "/notifications", name: "notifications" },
];

const ENV_SCREENS = [
  { path: "/applications", name: "applications" },
  { path: "/functions", name: "functions" },
  { path: "/databases", name: "databases" },
  { path: "/kv", name: "kv" },
  { path: "/jobs", name: "jobs" },
  { path: "/builds", name: "builds" },
  { path: "/releases", name: "releases" },
  { path: "/configs", name: "configs" },
  { path: "/git-credentials", name: "git-credentials" },
];
const ENV_DETAILS = [
  { kind: "applications", name: "application-overview" },
  { kind: "functions", name: "function-overview" },
  { kind: "databases", name: "database-overview" },
];

/**
 * Loaded state only. A page heading must be visible first: before the page
 * component mounts there is a moment with <main> but neither heading nor
 * skeleton, which a "no skeleton" check alone would let through.
 */
async function settleForScreenshot(page: Page, label: string): Promise<void> {
  await expect(page.getByRole("main")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Page not found" }), `404 at ${label}`).toHaveCount(0);
  await expect(page.getByRole("main").getByRole("heading", { level: 1 }).first()).toBeVisible();
  await expect(page.locator('[aria-busy="true"], .animate-pulse')).toHaveCount(0);
  await page.evaluate(() => document.fonts.ready);
}

async function prepare(page: Page, theme: (typeof THEMES)[number], size: { width: number; height: number }) {
  await page.setViewportSize(size);
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.clock.setFixedTime(FIXED_NOW);
  await setTheme(page, theme);
}

for (const theme of THEMES) {
  for (const { label, size } of VIEWPORTS) {
    test(`${theme} ${label}: Organization and Project screens match the baseline`, async ({ page }) => {
      test.setTimeout(SWEEP_TIMEOUT_MS);
      await prepare(page, theme, size);
      const projectUrl = await loginToProject(page);
      for (const { path, name } of PROJECT_PAGES) {
        await page.goto(`${projectUrl}${path}`);
        await settleForScreenshot(page, name);
        await expect(page).toHaveScreenshot(`${theme}-${label}-${name}.png`);
      }
    });

    test(`${theme} ${label}: Environment-scoped screens match the baseline`, async ({ page }) => {
      test.setTimeout(SWEEP_TIMEOUT_MS);
      await prepare(page, theme, size);
      const envUrl = await envBaseUrl(page, await loginToProject(page));
      for (const { path, name } of ENV_SCREENS) {
        await page.goto(`${envUrl}${path}`);
        await settleForScreenshot(page, name);
        await expect(page).toHaveScreenshot(`env-${theme}-${label}-${name}.png`);
      }
      for (const { kind, name } of ENV_DETAILS) {
        await page.goto(`${envUrl}/${kind}`);
        await settleForScreenshot(page, kind);
        const href = await page.locator("table tbody tr").first().getByRole("link").first().getAttribute("href");
        await page.goto(new URL(href ?? "", page.url()).toString());
        await settleForScreenshot(page, name);
        await expect(page).toHaveScreenshot(`env-${theme}-${label}-${name}.png`);
      }
    });

    test(`${theme} ${label}: Operator Console screens match the baseline`, async ({ page }) => {
      test.setTimeout(SWEEP_TIMEOUT_MS);
      await prepare(page, theme, size);
      for (const { path, name } of OPERATOR_PAGES) {
        await gotoOperatorPage(page, path);
        await settleForScreenshot(page, name);
        await expect(page).toHaveScreenshot(`operator-${theme}-${label}-${name}.png`);
      }
    });
  }
}
