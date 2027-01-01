import AxeBuilder from "@axe-core/playwright";
import { expect, type Page } from "@playwright/test";
import { CONSOLE_URL, OPERATOR_URL } from "../../playwright.mock.config";

// Must match THEME_STORAGE_KEY in web/packages/ui/src/theme/theme.tsx.
export const THEME_STORAGE_KEY = "minerva.theme";
export const THEMES = ["light", "dark"] as const;
export type Theme = (typeof THEMES)[number];

const WCAG_TAGS = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"];
const LOGIN_TIMEOUT_MS = 30_000;

export async function setTheme(page: Page, theme: Theme): Promise<void> {
  await page.addInitScript(([key, value]) => window.localStorage.setItem(key, value), [THEME_STORAGE_KEY, theme] as const);
}

export async function expectNoAxeViolations(page: Page, label: string): Promise<void> {
  const results = await new AxeBuilder({ page }).withTags(WCAG_TAGS).analyze();
  const summary = results.violations.map(
    (v) => `${v.id} (${v.impact}): ${v.help}\n${v.nodes.map((n) => `  ${n.target.join(" ")}`).join("\n")}`,
  );
  expect(summary, `${label} has axe violations`).toEqual([]);
}

/**
 * Waits until the page is a real, loaded screen. Not "networkidle": the
 * notification bell holds a streaming RPC open. A 404 or a skeleton would pass
 * axe vacuously, so both are ruled out; `expectRows` additionally requires a
 * populated table (the generated data should never leave a list empty).
 */
export async function settle(page: Page, opts: { expectRows?: boolean } = {}): Promise<void> {
  await expect(page.getByRole("main")).toBeVisible({ timeout: LOGIN_TIMEOUT_MS });
  await expect(page.getByRole("heading", { name: "Page not found" })).toHaveCount(0);
  if (opts.expectRows) {
    await expect(page.locator("table tbody tr").first()).toBeVisible();
  }
}

const GRAPH_STABLE_POLLS = 3;
const GRAPH_POLL_INTERVAL_MS = 400;

/**
 * Waits until the IAM graph has rendered its nodes and edge labels and the
 * layout has stopped moving (node count, edge-label count and the viewport
 * transform unchanged across consecutive polls). Without it axe can run before
 * the data loads or before fitView zooms, and pass vacuously.
 */
export async function settleGraph(page: Page): Promise<void> {
  await expect(page.locator(".react-flow__node").first()).toBeVisible({ timeout: LOGIN_TIMEOUT_MS });
  const snapshot = () =>
    page.evaluate(() =>
      [
        document.querySelectorAll(".react-flow__node").length,
        document.querySelectorAll(".iam-relation-edge-label").length,
        (document.querySelector(".react-flow__viewport") as HTMLElement | null)?.style.transform ?? "",
      ].join("|"),
    );
  let previous = "";
  let stablePolls = 0;
  await expect
    .poll(
      async () => {
        const current = await snapshot();
        stablePolls = current === previous ? stablePolls + 1 : 0;
        previous = current;
        return stablePolls;
      },
      { intervals: [GRAPH_POLL_INTERVAL_MS], timeout: LOGIN_TIMEOUT_MS },
    )
    .toBeGreaterThanOrEqual(GRAPH_STABLE_POLLS);
}

/** Logs in through the mock IdP, opens the first Organization and Project; returns the Project URL. */
export async function loginToProject(page: Page): Promise<string> {
  await page.goto(`${CONSOLE_URL}/`);
  await expect(page.getByRole("heading", { name: "Organizations" })).toBeVisible({ timeout: LOGIN_TIMEOUT_MS });
  await page.locator("table tbody tr").first().getByRole("link").first().click();
  await expect(page.getByRole("heading", { name: "Projects" })).toBeVisible();
  await page.locator("table tbody tr").first().getByRole("link").first().click();
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
  return page.url().split("#")[0].replace(/\/$/, "");
}

/** Opens the Environments page and returns the first Environment's base URL (`.../e/<env>`). */
export async function envBaseUrl(page: Page, projectUrl: string): Promise<string> {
  await page.goto(`${projectUrl}/environments`);
  await settle(page, { expectRows: true });
  const href = await page.locator("table tbody tr").first().getByRole("link").first().getAttribute("href");
  const base = new URL(href ?? "", page.url()).toString().match(/^.*\/e\/[^/]+/);
  expect(base, `environment link ${href}`).not.toBeNull();
  return base?.[0] ?? "";
}

/** Opens an Operator Console page (the first navigation goes through the mock IdP login). */
export async function gotoOperatorPage(page: Page, path: string): Promise<void> {
  await page.goto(`${OPERATOR_URL}${path}`);
  await settle(page);
}
