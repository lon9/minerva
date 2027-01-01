import { expect, type Page } from "@playwright/test";

// Must match e2e/web_console_operator_test.go's operatorConsoleE2EDefaultPort
// (MINERVA_E2E_OPERATOR_PORT overrides both sides).
export const OPERATOR_URL = `http://127.0.0.1:${process.env.MINERVA_E2E_OPERATOR_PORT ?? "4181"}`;

// Flat Operator routes (there is no Org/Project scope). Backends the harness
// does not run (audit, metering, execution platform) render their LoadError
// state, which is still a stable, checkable screen.
export const OPERATOR_PAGES = [
  { path: "/", name: "dashboard" },
  { path: "/access-requests", name: "access-requests" },
  { path: "/operators", name: "operators" },
  { path: "/trusted-system-services", name: "trusted-system-services" },
  { path: "/identity-providers", name: "identity-providers" },
  { path: "/clusters", name: "clusters" },
  { path: "/project-deletions", name: "project-deletions" },
  { path: "/orphaned-resources", name: "orphaned-resources" },
  { path: "/custom-domains", name: "custom-domains" },
  { path: "/databases", name: "databases" },
  { path: "/usage", name: "usage" },
  { path: "/notifications", name: "notifications" },
  { path: "/audit", name: "audit" },
] as const;

// Opens an Operator Console page. The first navigation goes through the mock
// IdP login; later ones reuse the session.
export async function gotoOperatorPage(page: Page, path: string): Promise<void> {
  await page.goto(`${OPERATOR_URL}${path}`);
  await expect(page.getByRole("main")).toBeVisible({ timeout: 30_000 });
  // Let skeletons and failed-query retries settle so the page is inspected in
  // its loaded (or errored) state, not a placeholder.
  await page.waitForLoadState("networkidle");
}
