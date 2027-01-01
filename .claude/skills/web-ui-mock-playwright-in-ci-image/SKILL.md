---
name: web-ui-mock-playwright-in-ci-image
description: "Use when running, verifying or updating the Playwright mock UI tests (web/e2e tests-mock, `pnpm test:ui-mock`, `npx playwright test -c playwright.mock.config.ts`), when the CI job `web-ui-mock` fails on toHaveScreenshot / visual baselines, or before committing web/e2e/tests-mock/visual.spec.ts-snapshots. Run them inside the CI Docker image mcr.microsoft.com/playwright, never on the host"
metadata:
  version: "1.0.0"
  source: local-session-analysis
---

# Run the mock Playwright suite in the CI image

CI's `web-ui-mock` job runs in `mcr.microsoft.com/playwright:v<ver>-noble`, and the
`chromium-linux` baselines are rendered there. Host fonts differ, so a host run fails
`toHaveScreenshot` even when CI passes. A host result says nothing about CI; never use
it to decide that CI is fixed or broken, and never update baselines on the host.

The tag must equal `@playwright/test` in `web/e2e/package.json` and `container.image`
of `web-ui-mock` in `.github/workflows/ci.yml`. Procedure source of truth:
"Updating the visual baselines" in `web/e2e/README.md`.

## Verify (no snapshot update)

From the repo root. The suite takes more than 10 minutes under WSL2: run it in the
background with output to a file, with no `timeout` wrapper (a `timeout` kill prints
only `Terminated`, and a pipe can still exit 0).

```sh
docker run --rm --ipc=host --user "$(id -u):$(id -g)" \
  -e CI=true -e HOME=/tmp -e COREPACK_HOME=/tmp/corepack -v "$PWD":/repo -w /repo/web/e2e \
  mcr.microsoft.com/playwright:v1.63.0-noble sh -c \
  'mkdir -p /tmp/bin && corepack enable --install-directory /tmp/bin && export PATH=/tmp/bin:$PATH \
   && npx playwright test -c playwright.mock.config.ts --workers=2 --reporter=line --output=/tmp/pw-out' \
  > "$SCRATCH/pw-docker.log" 2>&1; echo "exit=$?" >> "$SCRATCH/pw-docker.log"
```

Read the `passed` / `failed` summary and the `exit=` line in the log. Do not report
success from the background-task notification alone.

## Update baselines

Same command with `visual.spec.ts --update-snapshots` appended after the config flag
(see the README). Then run the verify command without `--update-snapshots`; it must
pass twice in a row. Check `git status` so only the intended PNGs changed, and
nothing root-owned appeared (`--user` and `--output=/tmp/...` prevent it).

## Notes

- Always pass `-e CI=true`. `playwright.mock.config.ts` switches on it (expect timeout
  5s -> 20s, navigation 30s -> 60s); without it the run is stricter than CI and fails
  on cold-start waits that CI tolerates.
- Stop the Kind dev stack (`minerva-dev-*`) and other heavy containers first. With it
  running, the same suite was ~22% slower and cold-start waits timed out; check
  `docker ps` and `free -m` before starting.
- A run that finishes early with `Terminated` or without a `passed`/`failed` summary
  is not a pass; read the log, do not trust the background-task exit code.
- A graph or canvas page can pass axe vacuously before its nodes render; wait for the
  content (see `settleGraph` in `web/e2e/tests-mock/support/mock.ts`) before checking.

- Visual failures mean the UI changed since the baselines were made, or the run was on
  the host. axe failures (e.g. `/iam/graph`) are not visual: baseline updates do not fix them.
- Load makes `toBeVisible` time out and can bake half-loaded screens into baselines;
  stop other heavy work (kind, Go builds) and keep `--workers=2` or lower.
