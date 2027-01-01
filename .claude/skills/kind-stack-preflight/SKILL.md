---
name: kind-stack-preflight
description: "Use before running or asking the user to run anything that talks to the Kind dev stack (minerva-dev) from the host — make dev-stack-bootstrap, minerva / minerva-operator CLI login or calls, SDK or e2e/devcluster runs, curl to localhost:8000/8001/4444 — and whenever such a command fails with 'not authenticated', connection refused, or invalid_client. Verify the port-forwards, kubeconfig and cluster state first and start the forwards yourself instead of handing the user setup steps"
---

# Kind stack preflight: check the host-side plumbing first

`make dev-stack-up` installs the Helm releases but opens **no** host port-forward,
and kind has no LoadBalancer. Everything on the host that reaches the stack goes
through the forwards that `deploy/dev/cluster/stack.sh forward` opens (the three
below, plus the Jaeger UI on 16686 when the stack was installed with `DEV_TRACING=1`):

| Port | Target | Used by |
|------|--------|---------|
| 8000 | `svc/traefik` (web) | Console, tenant API, `minerva` CLI, device-auth login |
| 8001 | `svc/traefik-internal` | `minerva-operator` (Operator entryPoint) |
| 4444 | `svc/hydra-public` | token endpoint |

They die on their own (Docker/WSL2 restarts, long idle). A missing forward
surfaces as `unavailable: resolve credentials: ...` or `connection refused` (a CLI built
before 2026-11-28 said `not authenticated` instead), so
never diagnose or hand the user login steps before checking them.

## Preflight (run it yourself, every time, before the command)

```sh
export KUBECONFIG=$HOME/.local/state/minerva/dev-cluster/kubeconfig   # up.sh's dedicated one
kind get clusters                                    # minerva-dev must exist
ss -ltn | grep -E ':(8000|8001|4444)\b'              # all three must listen
curl -s -o /dev/null -w '%{http_code}\n' --max-time 3 http://127.0.0.1:8000/
curl -s -o /dev/null -w '%{http_code}\n' --max-time 3 http://127.0.0.1:4444/health/ready
```

If a port is missing, start the forwards detached and wait for the ports (do not
`sleep`; the harness blocks it):

```sh
nohup setsid deploy/dev/cluster/stack.sh forward > tmp/kind-forward.log 2>&1 < /dev/null &
disown
until [ "$(ss -ltn | grep -cE ':(8000|8001|4444)\b')" -ge 3 ]; do sleep 1; done
```

`stack.sh forward` has `trap 'kill 0' EXIT`: it stops them together, so
if one port is dead while others listen, stop the stale `kubectl port-forward`
holding it by PID (`ss -ltnp "sport = :PORT"`), then restart.
**Never `pkill -f port-forward` (or any `pkill -f` pattern)**: it also matches the
Bash tool's own shell and kills the command (exit 144) with the forwards left dead.

The forwards drop again whenever `stack.sh up` / `make dev-stack-bootstrap`
restarts Traefik or Hydra. Re-run the `ss` check after either, and before every
CLI call in a long session.

## Then

- **`not authenticated` is not proof the user is logged out.** Rerun the same
  command with `--verbose` and read the cause: `dial tcp 127.0.0.1:4444: connection
  refused` (or 8000/8001) is a dead forward; fix it yourself and retry. Only
  `invalid_grant` / an expired or missing refresh token means a real login. You can
  also check that `~/.config/minerva/credentials.json` has an entry for the
  profile (print only the key names and `expiry`, never the tokens). Do not tell
  the user to log in before this check.
- **Operator login is the user's, but usually already done.** The Operator CLI
  profile `kind` refreshes its token automatically. Try the command first; only
  ask the user to run `minerva-operator auth login --profile kind ...` when
  `--verbose` shows a refresh/grant failure *with the forwards confirmed up*.
- `invalid_client` from a service (`metering-admin`, `database-admin`, ...) with a
  `bootstrap-placeholder` client means `bootstrap.sh` has not run yet, not a
  chart bug.
- Run `make dev-stack-bootstrap` only after the preflight; it is idempotent.
- For long work (Phase-style end-to-end checks), re-run the `ss` check if a
  command starts failing midway.

## Anti-patterns

- Telling the user to start `make dev-stack-forward` in another terminal instead
  of verifying and starting it yourself.
- Asking for a login before confirming 8000/8001/4444 listen.
- Assuming the forwards from an earlier turn are still alive.
