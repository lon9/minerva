import { expect, test } from "@playwright/test";
import { OPERATOR_PAGES } from "../tests/support/operator";
import { expectNoAxeViolations, gotoOperatorPage, setTheme, THEMES } from "./support/mock";

const ALL_PAGES_TIMEOUT_MS = 120_000;

for (const theme of THEMES) {
  test(`${theme} theme: Operator Console pages have no WCAG 2.2 AA violations`, async ({ page }) => {
    test.setTimeout(ALL_PAGES_TIMEOUT_MS);
    await setTheme(page, theme);

    for (const { path, name } of [...OPERATOR_PAGES, { path: "/services/graph", name: "service-graph" }]) {
      await gotoOperatorPage(page, path);
      await expect(page.locator("html")).toHaveClass(theme === "dark" ? /dark/ : /^(?!.*dark).*$/);
      await expectNoAxeViolations(page, `${theme} ${name}`);
    }
  });
}

// 390px (TST-14, DES-UX-06): the top bar once pushed the account button off the screen.
test("mobile: Operator Console pages have no horizontal overflow", async ({ page }) => {
  test.setTimeout(ALL_PAGES_TIMEOUT_MS);
  await page.setViewportSize({ width: 390, height: 844 });

  for (const { path, name } of OPERATOR_PAGES) {
    await gotoOperatorPage(page, path);
    // Measuring a skeleton would pass without ever looking at the data.
    await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    await expect(page.locator('.animate-pulse, [aria-busy="true"]')).toHaveCount(0);
    // The content scrolls inside <main>, so the document alone never shows its overflow.
    const overflow = await page.evaluate(() =>
      Math.max(...[document.documentElement, document.querySelector("main")].map((el) => (el ? el.scrollWidth - el.clientWidth : 0))),
    );
    expect.soft(overflow, `${name} scrolls horizontally by ${overflow}px`).toBeLessThanOrEqual(0);
  }
});
