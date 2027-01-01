---
name: sync-env-example
description: "Use whenever .env.example is created, edited, or a service config change adds, renames, removes, or re-defaults an environment variable (cmd/*/config.go, Procfile, scripts/dev-bootstrap.sh) — apply the same change to the gitignored local .env so it never drifts from the template, without overwriting existing values or exposing secrets"
metadata:
  version: "1.0.0"
  source: local-repo-analysis
---

# Keep .env in sync with .env.example

`.env.example` is the committed template; `.env` is the gitignored local copy
(`.gitignore`: `.env`, `.env.*`, `!.env.example`) that goreman/`make dev` and
`scripts/dev-bootstrap.sh` actually load. Whenever `.env.example` changes, make the
equivalent change to `.env` in the same task. A stale `.env` makes new services
fail to start or silently use defaults.

## Rules

1. **Never overwrite or print values.** `.env` holds real secrets (login provider
   secrets, `*_HYDRA_CLIENT_SECRET`, `IAM_ADMIN_DEV_MASTER_KEY`, GitHub App keys).
   Compare and report by **key name only**; do not `cat`/`Read` `.env` or echo values.
   Use `grep -c`, `grep -m1 '^KEY='`, key-name diffs, and `sed -i` on specific keys.
2. **Existing active value wins.** If `.env` already has `KEY=...` (active), keep it,
   even if the template default changed, unless the user asks to reset it. Mention
   it in the report when the template default changed.
3. **Added key**
   - active in the template: append/insert `KEY=<template value>` to `.env` in the
     matching section (add its section comment block too when the section is new).
   - commented in the template (opt-in service): add it **commented** the same way;
     do not enable it.
   - secret placeholder in the template (empty or `change-me`-style): copy the
     placeholder; tell the user it needs a real value (`make dev-bootstrap` fills the
     service-account ones).
4. **Renamed key**: carry the existing value over to the new name, then delete the old
   line (pre-release policy in AGENTS.md: no aliases).
5. **Removed key**: delete the line (and its now-orphaned comment) from `.env`.
6. **Keys only in `.env`** (e.g. written by `scripts/dev-bootstrap.sh`, such as
   `*_HYDRA_CLIENT_ID/SECRET`, or hand-added) are left alone.
7. **Commented ↔ active**: `dev-bootstrap.sh` enables the first `# KEY=` line in place
   (`set_env_var`). Mirror that: if `.env` has `KEY` active, a template switching it to
   commented does not disable it.
8. Comments in the template are documentation; copying them to `.env` is optional but
   keep `.env` section order close to the template so later diffs stay readable.
9. Never `git add` `.env` (ignored) and never paste its contents into commits, docs, or
   chat.

## Procedure

```sh
S=$TMPDIR   # or the session scratchpad
keys() { grep -E '^[[:space:]]*#?[[:space:]]*[A-Z][A-Z0-9_]*=' "$1" \
  | sed -E 's/^[[:space:]]*(#[[:space:]]*)?([A-Z][A-Z0-9_]*)=.*/\2/' | sort -u; }
keys .env.example > $S/ex.txt; keys .env > $S/env.txt
comm -23 $S/ex.txt $S/env.txt   # in template, missing from .env  -> add
comm -13 $S/ex.txt $S/env.txt   # only in .env -> bootstrap/hand-added (leave) or removed upstream (check git diff)
```

1. Edit `.env.example` (or read `git diff -- .env.example` if it was already changed).
2. For every added/renamed/removed key in that diff, apply rule 3–5 to `.env`.
3. Re-run the key diff; `comm -23` must be empty (every template key present in `.env`,
   active or commented).
4. If `.env.example` has a Go test guard (`cmd/iam-authz/envexample_test.go`), run only that package.
5. Report: keys added / renamed / removed in `.env`, keys whose template default
   changed but `.env` kept its value, and any key needing a real secret. Remind that
   running services need a restart (`make dev`/goreman) to pick up the change.

If `.env` does not exist, do nothing and say so (the user creates it with
`cp .env.example .env`).
