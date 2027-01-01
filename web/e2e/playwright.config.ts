import { defineConfig, devices } from "@playwright/test";

// Matches e2e/web_console_test.go's webConsoleE2EDefaultPort - the Go
// harness binds here unless MINERVA_E2E_PORT overrides both sides.
const PORT = process.env.MINERVA_E2E_PORT ?? "4180";
const BASE_URL = `http://127.0.0.1:${PORT}`;

/**
 * Drives the real web/console production build against a real
 * Postgres/Redis/Hydra + IAM Admin stack (only the OIDC identity provider is mocked - see
 * web/e2e/README.md and e2e/web_console_test.go). webServer starts that
 * whole stack and blocks until this config kills it after the suite runs.
 */
export default defineConfig({
  testDir: "./tests",
  fullyParallel: false,
  workers: 1,
  // The first login after the harness boots (cold Hydra/IAM Admin) can exceed
  // the 30s budget on a slow CI runner while later logins take ~2s, so retry
  // once in CI only; local runs stay strict.
  retries: process.env.CI ? 1 : 0,
  reporter: "list",
  use: {
    baseURL: BASE_URL,
    trace: "retain-on-failure",
  },
  webServer: {
    command: "./scripts/run-harness.sh",
    url: `${BASE_URL}/__e2e_fixtures__`,
    reuseExistingServer: !process.env.CI,
    // testcontainers pulling Postgres/Redis/Hydra images (first run) plus
    // pnpm building web/console can comfortably exceed Playwright's 60s
    // default before the health-check URL ever responds.
    timeout: 15 * 60 * 1000,
    stdout: "pipe",
    stderr: "pipe",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
