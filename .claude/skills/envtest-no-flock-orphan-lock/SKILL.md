---
name: envtest-no-flock-orphan-lock
description: "Use before running envtest-based Go tests (services/orchestrator, apis/paas/v1beta1, e2e/ with KUBEBUILDER_ASSETS, kvHarness/databaseHarness) and whenever a flock tmp/air-build.lock command hangs with no go test child, a build 'waits forever', or tests that passed in seconds suddenly stall. Do not wrap envtest runs in flock: an orphaned kube-apiserver inherits the lock fd and holds it. Find the holder with fuser and kill -9 that PID"
metadata:
  version: "1.0.0"
  source: local-session-2026-12-06
---

# envtest tests: never wrap them in `flock`, and how to free a stuck lock

## What went wrong (2026-12-06)

`flock tmp/air-build.lock go test ./services/orchestrator/...` was stopped
(TaskStop / timeout). `go test` died, but the envtest `kube-apiserver` it had
started as a child **survived and kept the inherited lock fd open**. Every later
`flock tmp/air-build.lock ...` then blocked forever. `ps` showed only the waiting
`flock` and no `go test` child, which looked like a hung build. It was not a code
problem and it wasted ~30 minutes.

`serialize-go-builds` says to wrap builds in `flock`. That is right for **compile**
work (`go build`, `go vet`, `go test` of packages without envtest). It is wrong for
tests that start `etcd` + `kube-apiserver` (envtest), because those outlive the test.

## Rules

1. **Compile / unit tests without envtest**: keep `flock tmp/air-build.lock go test ...`.
2. **envtest tests** (anything needing `KUBEBUILDER_ASSETS`: `services/orchestrator`,
   `apis/paas/v1beta1`, `e2e/` harnesses): run them **without `flock`**, and never at
   the same time as another heavy build. If you need serialization, compile first under
   flock (`flock tmp/air-build.lock go test -c -o /dev/null ./pkg`, or `go vet`), then run
   the tests unwrapped.
3. Run them in the background with output to a file and an `exit=` marker, and wait
   with a Monitor/notification, not `sleep` (see `background-command-wait-and-status`):
   `go test -timeout 20m ./apis/... > $LOG 2>&1; echo "exit=$?" >> $LOG`
4. `apis/paas/v1beta1` starts an apiserver per test and takes ~14 minutes. The default
   10-minute `go test` timeout fails it with a panic dump that looks like a hang in
   an unrelated test. Pass `-timeout 20m`.
5. `KUBEBUILDER_ASSETS=$HOME/.local/share/kubebuilder-envtest/k8s/1.37.0-linux-amd64`
   (check the version dir with `ls`).

## If a flock command is stuck

```sh
ps -eo pid,ppid,etimes,comm,args | grep -E "flock|go test|\.test"   # a flock with no go child = waiting
fuser -v tmp/air-build.lock                                         # who holds the lock?
```

If the holder is `kube-apiserver` or `etcd` (not a live `go`/`link`), it is an orphan:

```sh
kill -9 <that PID>      # SIGTERM does not end it; kill ONLY the PID fuser printed
```

Do not `pkill -f` by pattern (it matches your own shell, see
`background-command-wait-and-status`). A holder that is `go`/`link`/`compile` is a
real build: wait for it.
