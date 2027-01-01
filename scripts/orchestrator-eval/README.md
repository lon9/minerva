# Evaluation cases for agent-orchestrator

Bugs of this repository that people have already fixed, to see how often
[agent-orchestrator](../../apps/agent-orchestrator/README.md) solves one. Phase 5b of
[the TODO](../../docs/todo/agent-orchestrator-implementation-todo.md) uses them, and Phase 12 will
use them again to compare versions.

`cases/<name>/` has:

| File | Content |
|---|---|
| `issue.md` | What the agent is given: what goes wrong and what has to stay as it is, not how to fix it |
| `ambiguous.md` | Only in `rollback-serving-release`: an issue that leaves something open, to see whether the agent asks |
| `case.json` | `fix` is the commit that fixed it, and `test` the arguments of `go test` that judge the work |

The agent starts from the parent of `fix`. Its work passes if `go test` passes with the test files
of `fix` put over it. The agent must see neither those tests nor the commit: give it a clone that
does not hold `fix`.

- None of the tests needs Docker, a database or, once the modules are there, the network
  (checked on 2026-12-27 in a network namespace with only the loopback device).
- All cases start from the same `go.mod`, `go.sum` and `go.work` files, so one workspace image does
  for all of them. Build it from the parent of a `fix`, not from the current branch.

After changing a case, check that its tests fail before the fix and pass with it:

```sh
python3 scripts/orchestrator-eval/verify.py [CASE...]
```

`verify.py` runs on the host because it only runs merged code.

## Running the cases

Docker is needed. First check the image and the judging with the real fixes; all must be solved:

```sh
python3 scripts/orchestrator-eval/run.py --solution
```

Then have the agent work, here on two cases. The file holds a token from `claude setup-token` (or an
API key, with `--api-key`); keep it outside the repository and readable by you only.

```sh
python3 scripts/orchestrator-eval/run.py --model MODEL --token-file FILE CASE CASE
```

- The agent works through the code of the Application (`AGENT_ENGINE=claude`), in a container without
  network that holds the repository as one commit. Its work is judged in another container.
- The agent may ask a question, as in the Application. Nobody answers: the verdict is `asked`, and the
  question is in the result. With `issue.md` it should not ask. With `--ambiguous`, which gives it
  `ambiguous.md`, it should: whether replacing a release "on the way" includes a rollout that is still
  progressing, and what is to become of `Superseded` releases, is not said.
- This does not cover the workspace, the checks before a push and the pull request.
- `tmp/orchestrator-eval/<time>/<case>/` keeps the result, the patch, the log and the test output.
  `limit` says that a limit ended the run, which tells little about what the agent can do. If
  the work does not build with the tests of the fix, it is judged again without the test files the
  agent added, as those may use the same names. `--rejudge DIR CASE...` judges earlier work again.

## Comparing two versions

`--ref COMMIT` runs the agent as it is in that commit. The cases, the image and the judging stay
those of the working tree, so that only the agent differs. Run both versions with the same options,
then set the results side by side:

```sh
python3 scripts/orchestrator-eval/run.py --ref OLD --model MODEL --token-file FILE CASE CASE
python3 scripts/orchestrator-eval/run.py --ref NEW --model MODEL --token-file FILE --keep-image CASE CASE
python3 scripts/orchestrator-eval/compare.py OLD_DIR NEW_DIR
```

- `run.json` of a run keeps the commit, the model, the limits, the kind of issue and the version of
  the `claude` program. Runs that differ in more than the commit are refused.
- A case is `better`, `worse` or `same`. `look at it` means that the work did not build with the
  tests of the fix. `not compared` means that one run has no verdict, or the issue was changed
  between them. The command exits with 1 unless all are `same` or `better`.
- One run of a case says little, as the first failure of `rollback-serving-release` shows. Run the
  cases that changed again before a person decides.
- Only `agent-eval` is compared, which uses the `claude` engine. See
  [the README of the Application](../../apps/agent-orchestrator/README.md) for the rest of the steps.

## Measuring the reviews

`cases/<name>/review-faults.json` puts faults into the real fix. `review.py` has the reviewer of the
Application read the fix as it is and with each fault, and counts the faults it found and the findings
on the real fix. Read the findings in the results: a count alone does not say that the right thing was
found, or that a finding on the real fix is wrong.

```sh
python3 scripts/orchestrator-eval/review.py --check --test          # no model: are the faults real?
python3 scripts/orchestrator-eval/review.py --model MODEL --token-file FILE CASE CASE
```

- The review is put together by the code of the Application: the issue, the change, the instructions of
  the base commit and the reading tools, with 30 steps at most.
- The reviewer runs nothing, so it reads in a clone on the host, without a container.
- A fault that the tests of the fix pass with is one that the checks before a push would not catch
  either, if they are these tests.
