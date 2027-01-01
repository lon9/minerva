---
name: run-web-vitest-limited-workers
description: "Use when running vitest for the web/ frontend (web/console, web/operator-console, web/packages/*) — before any `vitest run`, `pnpm test`, or `pnpm --filter ... test` — or when vitest fails with 'Failed to start forks worker' / 'Timeout waiting for worker to respond' on WSL2. Run it scoped to the changed directory with --maxWorkers=2"
metadata:
  version: "1.0.0"
  source: local-session-analysis
  analyzed_commits: "ddb6e332"
---

# Run web vitest with `--maxWorkers=2`

Under WSL2, vitest's default worker pool starts too many forks at once. Wide runs
fail before any test executes:

```
Error: [vitest-pool]: Failed to start forks worker for test files .../home-redirect.test.tsx.
Caused by: Error: [vitest-pool-runner]: Timeout waiting for worker to respond
```

Only the files that happened to get a worker are reported (e.g. `Test Files 1 passed`
alongside `Errors 15 errors`), so the run looks partly green but most files never ran.

## Command

Run from the package directory, scoped to what you changed, with two workers:

```sh
cd web/console
npx vitest run src/features/storage src/app/router.test.tsx --maxWorkers=2
npx tsc --noEmit      # typecheck is separate and cheap
```

A 37-test feature directory finishes in about 7s this way; the same files under
`pnpm --filter ./console exec vitest run src/features/storage src/app` timed out.

## Rules

- Always pass `--maxWorkers=2`; add it to every `vitest run` you issue, including reruns.
- Scope to the changed feature directory plus the tests that reference its routes or
  shared components (for example `src/app/router.test.tsx` after a route change).
  Avoid running all of `src/app` or the whole package in one go.
- If the error above still appears, treat the run as invalid (not as a pass): rerun
  with `--maxWorkers=1`, and check `Test Files` counts match the files you named.
- Filter failures with `2>&1 | grep -E "×|FAIL|Tests |Test Files|Error:"`; the full
  DOM dump on a failed `findBy*` is very long.
- This is the frontend counterpart of the Go rule in `serialize-go-builds`: do not
  spend the machine's memory on whole-tree runs; leave full verification to CI.

## Test conventions that bite in this suite

- `ConfirmDialog` is a Radix AlertDialog: query it as `findByRole("alertdialog")`,
  not `"dialog"`. Create dialogs (`Dialog`) are `"dialog"`.
- Render features with `renderFeature` (`src/test/render-feature.tsx`); it supplies
  query client, router, toasts and i18n, and exposes `data-testid="location"`.
