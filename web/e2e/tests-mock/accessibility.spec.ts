import { expect, test } from "@playwright/test";
import { envBaseUrl, expectNoAxeViolations, loginToProject, setTheme, settle, settleGraph, THEMES } from "./support/mock";

const PAGE_SWEEP_TIMEOUT_MS = 180_000;

// Project-scoped pages (relative to the Project dashboard URL).
const PROJECT_PAGES: ReadonlyArray<{ path: string; expectRows: boolean }> = [
  { path: "", expectRows: false },
  { path: "/iam/service-accounts", expectRows: true },
  { path: "/iam/roles", expectRows: true },
  { path: "/iam/groups", expectRows: true },
  { path: "/audit", expectRows: false },
  { path: "/usage", expectRows: false },
  { path: "/notifications", expectRows: false },
  // The graph is a canvas of node buttons, not a table (TST-14).
  { path: "/iam/graph", expectRows: false },
];

// Environment-scoped pages (relative to /e/<env>) and the detail tabs of each resource kind.
const ENV_PAGES = ["/applications", "/functions", "/databases", "/kv", "/jobs", "/workspaces", "/builds", "/releases", "/configs", "/git-credentials"];
const DETAIL_KINDS: ReadonlyArray<{ kind: string; tabs: string[] }> = [
  { kind: "applications", tabs: ["", "/releases", "/logs", "/metrics", "/settings"] },
  { kind: "functions", tabs: ["", "/versions", "/triggers", "/invoke", "/settings"] },
  { kind: "databases", tabs: ["", "/backups", "/connection", "/usage", "/settings"] },
];

for (const theme of THEMES) {
  test(`${theme} theme: Organization and Project pages have no WCAG 2.2 AA violations`, async ({ page }) => {
    test.setTimeout(PAGE_SWEEP_TIMEOUT_MS);
    await setTheme(page, theme);
    const projectUrl = await loginToProject(page);
    await expect(page.locator("html")).toHaveClass(theme === "dark" ? /dark/ : /^(?!.*dark).*$/);

    for (const { path, expectRows } of PROJECT_PAGES) {
      await page.goto(`${projectUrl}${path}`);
      await settle(page, { expectRows });
      if (path === "/iam/graph") {
        await settleGraph(page);
        // axe's target-size lets a small target pass when nothing is near it (DES-UX-19).
        const sizes = await page
          .locator(".iam-relation-edge-label button")
          .evaluateAll((buttons) => buttons.map((b) => Math.min(b.getBoundingClientRect().width, b.getBoundingClientRect().height)));
        expect(sizes.length, "the graph has no removable relationships to measure").toBeGreaterThan(0);
        // Rounded: the label is scaled by 1/zoom inside the zoomed canvas.
        expect(Math.round(Math.min(...sizes)), `${theme} /iam/graph has a button under 24px`).toBeGreaterThanOrEqual(24);
      }
      await expectNoAxeViolations(page, `${theme} ${path || "/dashboard"}`);
    }
  });

  test(`${theme} theme: Environment-scoped list pages have no WCAG 2.2 AA violations`, async ({ page }) => {
    test.setTimeout(PAGE_SWEEP_TIMEOUT_MS);
    await setTheme(page, theme);
    const envUrl = await envBaseUrl(page, await loginToProject(page));

    for (const path of ENV_PAGES) {
      await page.goto(`${envUrl}${path}`);
      await settle(page);
      await expectNoAxeViolations(page, `${theme} ${path}`);
    }
  });

  // One test per resource kind keeps each sweep well under the timeout on slow CI runners.
  for (const { kind, tabs } of DETAIL_KINDS) {
    test(`${theme} theme: ${kind} detail pages have no WCAG 2.2 AA violations`, async ({ page }) => {
      test.setTimeout(PAGE_SWEEP_TIMEOUT_MS);
      await setTheme(page, theme);
      const envUrl = await envBaseUrl(page, await loginToProject(page));

      // Detail slugs come from the generated list, not from a fixed name.
      await page.goto(`${envUrl}/${kind}`);
      await settle(page, { expectRows: true });
      const href = await page.locator("table tbody tr").first().getByRole("link").first().getAttribute("href");
      const detailUrl = new URL(href ?? "", page.url()).toString().replace(/\/$/, "");
      for (const tab of tabs) {
        await page.goto(`${detailUrl}${tab}`);
        await settle(page);
        await expectNoAxeViolations(page, `${theme} ${kind}${tab || " overview"}`);
      }
    });
  }
}

// Narrow widths (TST-14, DES-UX-06): the 390px and 768px layouts must not scroll
// sideways or push the Environment switcher out of view.
const NARROW = [
  { label: "mobile", size: { width: 390, height: 844 } },
  { label: "tablet", size: { width: 768, height: 1024 } },
] as const;

for (const theme of THEMES) {
  for (const { label, size } of NARROW) {
    test(`${theme} ${label}: dashboard and Environment lists have no axe violations or horizontal overflow`, async ({ page }) => {
      test.setTimeout(PAGE_SWEEP_TIMEOUT_MS);
      await page.setViewportSize(size);
      await setTheme(page, theme);
      const projectUrl = await loginToProject(page);
      const envUrl = await envBaseUrl(page, projectUrl);
      // The audit log and the notifications have nothing focusable in their rows, so only the
      // scrolling region itself lets a keyboard reach their right-hand columns (DES-UX-19).
      const urls = [projectUrl, `${projectUrl}/audit`, `${projectUrl}/notifications`, ...ENV_PAGES.map((p) => `${envUrl}${p}`)];
      for (const url of urls) {
        await page.goto(url);
        // A table with no rows yet does not scroll, and axe would have nothing to report.
        await settle(page, { expectRows: /\/(audit|notifications)$/.test(url) });
        await expectNoAxeViolations(page, `${theme} ${label} ${url}`);
        // The content scrolls inside <main>, so the document alone never shows its overflow.
        const overflow = await page.evaluate(() =>
          Math.max(...[document.documentElement, document.querySelector("main")].map((el) => (el ? el.scrollWidth - el.clientWidth : 0))),
        );
        expect(overflow, `${label} ${url} scrolls horizontally by ${overflow}px`).toBeLessThanOrEqual(0);
        if (url !== projectUrl) {
          // Hit-tested without scrolling: a switcher cut off by its neighbour is not on the screen.
          const switcher = page.locator("header nav ol button").last();
          const onScreen = await switcher.evaluate((button) => {
            const box = button.getBoundingClientRect();
            return button.contains(document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2));
          });
          expect(onScreen, `${label} ${url} hides the Environment switcher`).toBe(true);
        }
      }
    });
  }
}
