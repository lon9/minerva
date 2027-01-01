import { defineConfig, devices } from "@playwright/test";

// Backend-less UI debugging: drives the Vite dev servers in `--mode mock`
// (MSW + mock IdP, see web/packages/mocks). Separate from playwright.config.ts,
// which runs the real stack. Use `localhost`, not 127.0.0.1: the mock IdP
// derives its issuer from the Host header.
export const CONSOLE_URL = "http://localhost:5173";
export const OPERATOR_URL = "http://localhost:5174";

export default defineConfig({
  testDir: "./tests-mock",
  fullyParallel: true,
  workers: 2,
  reporter: "list",
  // CI runs the Vite dev servers on 2 vCPUs, where cold module transforms make
  // first paints slow; the default 5s expect timeout is too tight there.
  expect: { timeout: process.env.CI ? 20_000 : 5_000 },
  // The per-test limit too: the first journey of a shard (login, create,
  // detail, logs) takes ~9s locally but exceeded the default 30s on CI.
  timeout: process.env.CI ? 90_000 : 30_000,
  use: { trace: "retain-on-failure", navigationTimeout: process.env.CI ? 60_000 : 30_000 },
  webServer: [
    {
      command: "pnpm -C ../.. --filter @minerva/web-console dev:mock",
      url: CONSOLE_URL,
      reuseExistingServer: true,
      timeout: 120_000,
    },
    {
      command: "pnpm -C ../.. --filter @minerva/operator-console dev:mock",
      url: OPERATOR_URL,
      reuseExistingServer: true,
      timeout: 120_000,
    },
  ],
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
