---
name: background-command-wait-and-status
description: "Use whenever a long command (stack.sh up/workload, redeploy.sh, helm upgrade, go build/test, docker/kind operations) is started in the background, whenever you must wait for it to finish, and whenever the user asks 'まだ？' / 'is it done yet?'. Track it by recorded PID and log evidence, never pgrep -f / pkill -f, and verify the real state before telling the user it is still running"
---

# Waiting on background commands and reporting their status

Past failure (2026-11-07): the wait loop `until ! pgrep -f "stack.sh up"` matched its **own**
shell's command line, so it never saw the job finish. The job had completed, but the user was
told "still running" twice after asking "まだ？". Do not repeat this.

## Start: record the PID and a log

```sh
mkdir -p tmp
nohup setsid <command> > tmp/<name>.log 2>&1 < /dev/null &
echo $! > tmp/<name>.pid
```

`stack.sh` must not be wrapped in an outer `flock` (it takes `air-build.lock` itself).

### Do not stack the two kinds of backgrounding

The Bash tool's `run_in_background: true` and the shell's own `nohup setsid ... &` are **not**
interchangeable, and combining them breaks completion notices (2026-11-12): the harness tracks only
the outer shell, which returns in seconds, so its "completed" notification arrives while the real job
is still running. Pick one:

- **Harness-managed (preferred when you only need the result):** run the command directly with
  `run_in_background: true`, no `nohup`/`setsid`/`&`. The notification then means the job finished.
  Read the output file only for the outcome, not to poll.
- **Self-managed (when it must outlive the session, or you want a PID file):** `nohup setsid ... &`
  in a normal (foreground) Bash call, as above. Then the harness gives you **no** completion notice
  at all; wait with `Monitor` and the `kill -0` loop below, or check the PID and log yourself.

Treat any "completed" notice for a self-managed job as unrelated to the job: check the PID and the
log tail before saying anything about its state.

`Monitor` is a deferred tool: load its schema with `ToolSearch` (`select:Monitor`) before the first
call, and pass `description` and `timeout_ms`.

## Wait: by PID, not by name

```sh
# Monitor / until-loop body: kill -0 checks that exact PID only
while kill -0 "$(cat tmp/<name>.pid)" 2>/dev/null; do sleep 5; done
tail -n 15 tmp/<name>.log
```

- **Never** use `pgrep -f`, `pkill -f`, or `ps | grep <name>` without `grep -v grep` as the
  completion test. The waiting shell's own command line contains the pattern, and `pkill -f`
  also kills the Bash tool's shell (exit 144).
- A PID that setsid/nohup re-parented may differ from `$!`; if `kill -0` says gone immediately,
  inspect the log before assuming success.
- Use Monitor with an until-loop for the wait. Foreground `sleep` is blocked.

## Report: answer from evidence

When the user asks "まだ？" or a Monitor notice arrives, **check first, then answer**:

1. Is the PID alive? `kill -0 $(cat tmp/<name>.pid)`; also
   `ps -eo pid,etime,args | grep <name> | grep -v grep`.
2. Is the log advancing? Compare `date` with `stat -c %y tmp/<name>.log` and read the last lines.
3. Does the result exist? (`helm list -A`, `kubectl get pods -A`, the expected Secret/Pod/file.)

Then say which of these you saw. Never say "still running" when the log has not advanced and no
process is found; say it finished (or died) and report the outcome. If the job exited, say whether
the log ends in success or an error, with the line.

## Anti-patterns

- Replying "まだ実行中です" from the previous tool output without a fresh check.
- Completion tests that can match the checker itself (`pgrep -f`, unanchored `ps | grep`).
- Treating "process gone" as success without reading the log tail and the resulting state.
