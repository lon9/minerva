# Agent evaluation

Runs the representative scenario ([task.txt](task.txt), in Japanese) once: `claude -p`, with no
built-in tools, deploys a sample with minerva's tenant MCP tools against the Kind dev stack. It
reports what was done and what it cost, to compare with earlier runs in
[the TODO](../../docs/todo/agent-platform-implementation-todo.md). Run it by hand after a change to
the MCP tools, their descriptions or the server instructions. It is not part of CI.

## What a run costs

About $0.25 to $0.7 of model usage and 2 to 5 minutes. It builds and deploys for real in the Kind stack.

## Before running

- The Kind stack is up, `deploy/dev/cluster/stack.sh forward` is running (ports 8000 and 4444) and
  `KUBECONFIG` points at it. The script opens its own forwards for Hydra's admin API and the
  iam-authz metrics, and closes them.
- `claude` is installed and signed in.
- After the Kind node containers restarted, the nodes may have lost the `/etc/hosts` entry for
  `registry-admin` (`post_install_registry_admin` in `stack.sh`); deploys then fail with
  `ImagePullFailed`.
- A Project that has the GitHub App connected to the sample repository named in `task.txt`.
- Your principal id (`minerva iam whoami`). The script gets tokens for it through Hydra's admin
  API, so it works only against the local stack.
- Nothing else uses MCP while it runs: the rate limit counter it reads covers every MCP client.

## Running

```sh
python3 scripts/agent-eval/run.py --subject PRINCIPAL_ID --project PROJECT_ID
```

`--tool-search` leaves tool search on in the client (off by default, so every tool is loaded and
runs stay comparable), `--model` and `--budget-usd` change the model and the spending cap, and
`--keep` keeps the Environment.

## Reading the result

Each run writes `tmp/agent-eval/<time>/`:

| File | Content |
|---|---|
| `summary.json` | Steps, calls, errors, time, tokens, cost and rate limit numbers |
| `report.md` | What the agent said it did |
| `calls.jsonl` | Each tool call with its arguments and result |
| `run.jsonl`, `claude.err` | The output of `claude` |

- `steps` only says that the calls for a step succeeded. Read `report.md` too. Step 4 of the task (a
  URL a browser can open with sign-in) is not checked: minerva cannot provide one yet.
- `left_environment` says the Environment was still there when the agent finished. With
  `owned_by_task` it is removed when its Task expires; the script deletes it right away anyway, and
  only that one. What the build leaves in the Project (a registry repository) stays.
- `rate_limit.requests` counts Gateway requests, which is more than tool calls: a
  `wait_for_resource` call reads every 2 seconds.
- Runs vary a lot (the same conditions have differed by a factor of two), so one run shows where the
  agent got stuck, not a small difference in cost.

## Running several agents at once

```sh
python3 scripts/agent-eval/parallel.py --subject PRINCIPAL_ID --project PROJECT_ID [--agents 3]
```

It creates one parent Task, starts the agents together ([task-parallel.txt](task-parallel.txt)), each
with its own token and `client_id` but the same user, so each has its own rate limit and all share the
user's combined one (ADR-0162). Each agent makes a child Task and an Environment, deploys the sample,
runs a command in a workspace and saves a note. Nobody deletes anything:
the script closes the parent Task and measures how long the child Tasks and Environments take to go,
then deletes only what is left of its own (`--keep` skips the close). `summary.json` has each agent's
steps, calls, errors and cost, the shared rate limit numbers and the cleanup result; each agent's own
files are in `agent-N/`.

It costs about $0.3 per agent. Same requirements as a single run, and the same caveat: nothing else may
use MCP while it runs.

## Tests

```sh
cd scripts/agent-eval && python3 -m unittest
```
