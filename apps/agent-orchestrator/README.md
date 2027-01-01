# agent-orchestrator

An Application that takes one request, has an agent fix it in an isolated Workspace, and opens a PR. The design is in [agent-orchestrator-design.md](../../docs/design/agent-orchestrator-design.md), and the implementation status is in the [TODO](../../docs/todo/agent-orchestrator-implementation-todo.md).

When it receives a request, it imports the target repository, creates a Task and a Workspace, and has the agent fix it. It inspects the result, runs the [repository's checks](#target-repository-settings), pushes to the `agent/<work ID>` branch, and creates a Draft pull request. Received requests are stored in a Database as "works" and processed in order ([concurrency](#concurrency); one at a time by default).

**Current state: on Kind, with a public repository and Qwen, we have gone from a request through a check failure and fix to a Draft PR.**

**Put only this app in a dedicated Environment.** The app does not authenticate by itself, so other apps in the same Environment could start works or read stored request texts without going through IAM.

**Run it in a dedicated Project.** Closing a Task requires `project.environments.delete`, so the ServiceAccount of this Application can delete any Environment in the Project, including the databases inside it. This app handles untrusted request texts.

## Setup

Replace `<...>` with your own values. The CLI is `minerva`. You need a platform on which RWX Volumes are available.

1. Create the Project, services and Environment.

   ```sh
   minerva projects create --name <project> --organization <organization>
   for s in registry storage application build release workspace secret config database; do
     minerva projects services enable "$s" --project <project>
   done
   minerva projects environments create --project <project> --name <environment>
   ```

2. Before building, create one workload. The Namespace is created by the first workload. The manifest will manage it under the same name, so create it empty here.

   ```sh
   minerva applications create --project <project> --environment <environment> --name agent-orchestrator
   deploy/build-images.sh --project <project> --environment <environment>
   ```

3. Register the secrets. Do not write values on the command line; pass them on standard input. Create the GitHub token as described in [Preparing GitHub](#preparing-github).

   ```sh
   minerva secrets create llm-api-key --project <project>
   minerva secrets versions add llm-api-key --project <project> --data-file -
   minerva secrets create github-token --project <project>
   minerva secrets versions add github-token --project <project> --data-file -
   ```

4. Fill in the `<...>` in [deploy/manifest.yaml](deploy/manifest.yaml) and apply it (`apply` creates a Release and activates it).

   ```sh
   minerva apply -f deploy/manifest.yaml --adopt
   ```

   The manifest also creates the ServiceAccount, custom role, RoleBinding and Workload Identity binding ([ADR-0180](../../docs/adr/0180-manifests-declare-iam-resources-bound-only-within-the-same-manifest.md)). Whoever applies it must hold all permissions of the role and be able to manage IAM. If you have created a ServiceAccount or role of the same name by hand, `apply` stops. Delete it first.

   A Database (`db.nano`, 1GB) is also created. Until the Database is usable, the app returns `503` and waits.

## Registering as a template

To deploy it repeatedly into other Projects, register [deploy/template.yaml](deploy/template.yaml). The description is [deploy/template-description.txt](deploy/template-description.txt), which tells users about the preparation on the external services and that it must run in a dedicated Project.

```sh
minerva templates create --project <project> --name agent-orchestrator -f deploy/template.yaml \
  --description "$(cat deploy/template-description.txt)" \
  --param app_image --param workspace_image --param llm_model --param repository \
  --param llm_base_url=https://dashscope-intl.aliyuncs.com/compatible-mode/v1 \
  --param workspace_plan=small \
  --param llm_key_version:integer=1 --param github_token_version:integer=1
```

Choose the template on the "Apply manifest" screen of the Web Console, enter the parameters and secret values, and apply. Specify images, with their digest, that can be pulled from the destination Project. After adding a version to a secret, change the version parameter and apply again. The template also creates the ServiceAccount and role. The diff screen before applying shows the permissions that will be granted.

## Preparing GitHub

Connect to GitHub in one of the following ways. For running it permanently, we recommend a **GitHub App**.

| | GitHub App | fine-grained PAT |
|---|---|---|
| Author of PRs and comments | `<app name>[bot]` | The person who created the PAT |
| Change requests from people (Request changes) | Possible | Not possible on your own PR |
| Credentials | A private key. Tokens that expire in 1 hour are made from it | A token valid until its expiry |
| Distinction in Rulesets | Only the App can be restricted | Cannot be distinguished from the person who created it |

### GitHub App

1. Create it from Settings → Developer settings → GitHub Apps → New GitHub App. Untick Active of the Webhook. Make it an App dedicated to this application.
2. Set repository permissions to only **Contents: Read and write**, **Pull requests: Read and write**, **Issues: Read and write** and **Actions: Read-only**. Their uses are the same as for the token below. **Do not grant Workflows.**
3. Install it on only the one target repository with **Only select repositories**.
4. Create a private key, put the contents of the downloaded PEM file in a Secret and pass it as `GITHUB_APP_PRIVATE_KEY`. Set `GITHUB_APP_ID` to the App ID or Client ID. Remove `GITHUB_TOKEN` (the app does not start with both).

- If the private key leaks, tokens can keep being created until it is revoked. If it leaks, delete the key on the App's settings page.
- Tokens are created narrowed to the target repository and the permissions above, even if the App has broader permissions.
- If you add permissions later, **also approve them on the installation side** (Settings → Applications → Configure of the App → Review request). Saving them in the App settings alone has no effect. After approval it takes up to about 1 hour to take effect (restarting the app makes it effective immediately).
- The bundled template is for a PAT. To use an App, edit `apps/agent-orchestrator/deploy/manifest.yaml`.

### Token

To use a PAT, create a fine-grained PAT restricted to the one target repository. Set repository permissions to only **Contents: Read and write**, **Pull requests: Read and write**, **Actions: Read** and **Issues: Read and write**. Actions is used to read the CI results and logs of pull requests. The app works without it, but does not look at CI results (`ci` becomes `unreadable`). Issues is used to write [notices to people](#notices-to-people), to [start from issues](#starting-from-issues), and to write questions and results on that issue. Works proceed without it, but notices appear only in logs and nothing starts from issues. With only `Read`, works start from issues, but notices fail with `403` at the comment (only an empty issue "agent-orchestrator: notices" is created). Questions and results cannot be written on issues either. **Do not grant Workflows.**

### Changing the target repository

**Use a new Database.** Issue numbers of the previous repository remain, so notices and comments could be written on a different issue with the same number in the new repository.

### Ruleset (restrict pushes to `agent/*`)

Rulesets decide exceptions by **account role or team**, not by token. If the app's token belongs to the same account as a person, you cannot allow the person while forbidding the app. With a GitHub App, it is enough not to put the App in the Bypass list, and the table below suffices (expected to work on personal repositories too; not verified). With a PAT, do the following.

- Make the target repository one **owned by an Organization**.
- Add an account dedicated to this app to the Organization and give it only the **Write** role on the target repository. Create the PAT with that account (resource owner is the Organization).
- This is not possible for a repository under a personal account (a fine-grained PAT cannot be used as a collaborator on another person's repository). If you use your own PAT, only the code of this app restricts pushes to `agent/*`.

In the repository's Settings → Rules → Rulesets → New ruleset, create two. Set Enforcement status to Active for both.

| | New branch ruleset | New tag ruleset |
|---|---|---|
| Targets | All branches, excluding `agent/*` | All tags |
| Rules | Restrict creations, Restrict updates, Restrict deletions | The same three |
| Bypass list | Repository admin, the developers' Team | Repository admin, the release managers' Team |

- **Do not put the Write role in the Bypass list.** The app's account would pass too.
- Tags are restricted too because pushing a tag can run a release workflow.
- **To use [auto-merge](#auto-merge), this is not enough.** The New branch ruleset also forbids updating main, so the app cannot merge. Use the form in that section.
- On private repositories, Rulesets may be unavailable depending on the plan (not verified; check on the settings page).

### CI and secrets

`agent/*` is a branch of the same repository, so CI that runs on pull requests or pushes **runs code written by the agent with access to repository secrets**. The app rejects changes to `.github/`, but tests, `Makefile` and build scripts that CI runs can be changed. If instructions are injected into the request text or repository contents, secrets can leak this way. Do one of the following.

- Make CI secrets Environment secrets, and exclude `agent/*` from the branches that can deploy.
- Do not run CI jobs on `agent/*` branches, or require human approval.
- Use it on a repository that has no secrets whose leak would matter.

## Usage

The public endpoint requires IAM authentication (the caller needs `application.applications.invoke`). From your machine, use `minerva applications proxy`.

```sh
minerva applications proxy agent-orchestrator --project <project> --environment <environment> --port 8081
curl -H 'Content-Type: application/json' -d '{"issue":"<request>"}' http://127.0.0.1:8081/works
curl http://127.0.0.1:8081/works/<id>
```

| Endpoint | Description |
|---|---|
| `POST /works` | Accepts a request and returns `202`. With an `Idempotency-Key` header, resending with the same key returns the previous work instead of creating a new one. `429` when 20 are waiting, counting both those queued and those waiting on external outages. [Priority and dependencies](#priority-and-dependencies) can also be specified |
| `GET /works`, `GET /works/<id>` | Up to 50, newest first (request text omitted; priority, dependencies and what it is waiting for are shown), or one (with the request text, questions and answers) |
| `POST /works/<id>/cancel` | Cancels a work. A running one is stopped and cleaned up. Pushed branches and pull requests are not deleted |
| `POST /works/<id>/questions/<number>/answer` | Answers a [question](#answering-questions). The body is `{"answer": "<answer>"}`. `409` if it is not waiting for that question |
| `POST /pause`, `POST /resume` | Stops or resumes starting new works. Requests are still accepted while stopped. Works already started continue |
| `GET /status` | IDs of running works (`running`), counts, number of questions waiting for an answer (`unanswered_questions`), longest waiting time, breakdown of failure reasons, works started and tokens used today (UTC) (`today_started`, `today_tokens`) and their limits (`daily_works`, `daily_tokens`), time and tokens per work |
| `GET /healthz` | `500` if processing is stuck. `200` even if the Database, GitHub or the LLM is down |

`POST` requires `Content-Type: application/json` even without a body (e.g. `curl -X POST -H 'Content-Type: application/json' .../pause`). While the Database is unavailable, everything except `/healthz` returns `503`.

### Work states

`queued` (waiting) → `running` → one of `succeeded`, `failed` or `canceled`. Only one runs at a time.

- **If the app dies midway:** it is picked up again after at most about 5 minutes and continues from where it last saved. When only the container dies and the Pod stays, it takes about 10 minutes until authentication to minerva becomes usable. If already pushed, only the pull request is created without running the agent. If not yet pushed, the agent is redone from the same base commit. A work that dies 4 times in a row is failed.
- **When the LLM, GitHub or minerva API is temporarily unavailable:** it becomes `waiting`, retries 10 times at 1-minute intervals, then widens the interval up to 32 minutes. It fails after 50 attempts (about 1 day).
- **When an LLM or GitHub key is rejected, or the role lacks permissions:** that work fails and new works stop. Replace the key and resume with `POST /resume`.
- **When 3 works fail in a row:** new works stop. Check the cause and resume with `POST /resume`.
- **After opening the pull request:** it is `waiting` (`waiting_for` is `ci`) until the GitHub Actions results are out. See [below](#handling-ci-results).
- **When changes are requested on the pull request:** the finished work is resumed and fixes the same pull request. See [below](#handling-change-requests).
- If a pull request is closed without merging, the work is not redone. If the `agent/<work ID>` branch has commits that this app did not create, it fails without overwriting them.

#### Starting from issues

Set a label name in `GITHUB_ISSUE_LABEL` to start works from issues with that label. Without it, nothing starts from issues.

```yaml
# data of the Config in deploy/manifest.yaml
GITHUB_ISSUE_LABEL: agent
```

**Each start costs money.** Check the [daily limits](#limits) first. Only issues satisfying all of the following are started.

- It is open.
- The person who last applied the label can write to the repository (Write, Maintain, Admin). Labels applied by Triage users and bots are ignored.
- It has no assignee.
- No open pull request is linked to it (written like `Closes #12`, or linked in the GitHub UI).

How it behaves:

- It polls at intervals of at least 2 minutes. It accepts issues while a work is running, but starts them only after a [slot](#concurrency) is free.
- The request text is the title and body at the time of acceptance. Later edits are not reflected. Comments are not passed. Issues whose title or body was edited by someone without write access after the label was applied and before acceptance are not started (the number appears in the log). Reread the content, then remove and reapply the label. **For issues written by others, read the body before applying the label.** Parts not visible on screen, such as HTML comments, are also passed, so check in the edit view.
- The above conditions are checked once more just before the LLM starts being used. If you remove the label, assign someone, link a pull request or close the issue while it is queued, the work becomes `canceled` (not counted in the daily count). Reapply the label to start it. It does not stop after the LLM starts being used; use `POST /works/<id>/cancel` to stop it.
- One application of the label starts only once. To start a failed work again, remove and reapply the label **after the work has finished**. Reapplying while queued cancels the previous work and accepts the new content. Reapplying after the LLM starts being used is ignored.
- Works started from issues are at most 10 of the 20 queued slots. Any beyond that are accepted when slots free up.
- On public repositories, outsiders can also prevent an issue from starting by writing `Closes #<number>` in a pull request. In that case, close that pull request and reapply the label.
- Labelled open issues are looked at from the oldest, up to 500.
- The pull request says `Closes #<number>`. Merging into the default branch closes the issue.
- `issue_number` of `GET /works/<id>` tells which issue a work is for. Labels that do not meet the conditions are silently ignored.
- **It comments on issues only for [questions](#answering-questions) and results.** The result is written once when the work ends as `succeeded` or `failed` (pull request URL, CI result, kind of failure). Starting, cancellation and merging are not written. The failure reason text can contain the request text or command output, so see it with `GET /works/<id>`. If it cannot write, it retries at intervals for about 2 days (the log is `write a comment on an issue`). If the issue has been deleted, it gives up immediately.
- When it cannot read, it retries after 2 or 15 minutes and logs the reason (`look for marked issues`). Other works proceed meanwhile.

#### Priority and dependencies

```sh
curl -H 'Content-Type: application/json' \
  -d '{"issue":"<request>","priority":"high","depends_on":["<ID of the work to finish first>"]}' http://127.0.0.1:8081/works
```

Both are optional. `priority` is `high`, `medium` or `low`; omitting it gives the same order as `medium`. `depends_on` takes up to 20. They cannot be changed after acceptance. A nonexistent work or any other value returns `400`.

The next work to run is decided by looking at the rows from the top.

1. Continuation of works already started
2. `priority`
3. The priority assigned by [triage](#triage-and-splitting-of-tasks). It goes up one step for every 24 hours in the queue (without triage, all are medium)
4. Those with more works waiting behind them
5. Order of acceptance

- **`low` never goes ahead of other works however long it waits.** It does not start while new works keep arriving.
- **A work does not start until the pull requests of its dependencies are merged.** A dependency merely becoming `succeeded` does not start it. Meanwhile it is `waiting` (`waiting_for` is `dependency`), and `merged` in `depends_on` shows which one it is waiting for.
- Whether a merge happened after the dependency finished, or while waiting for an answer to a question, is checked at intervals of at least 2 minutes.
- If a dependency's pull request is closed, or it ends without creating one, all works waiting for it become `canceled`. The reason appears in `error`. It is not counted in "3 failures in a row".
- Even if a dependency is `failed` or `canceled`, it keeps waiting as long as the pull request is open. It starts if a person fixes and merges it. If you do not want it to wait, close the pull request or cancel the waiting work.
- Up to 20 works can wait for dependencies. Beyond that, `429` is returned. This is counted separately from the 20 queued.

#### Triage and splitting of tasks

If `triage: true` is written in the target repository settings, the model reads each work requested through the API or an issue once before starting it. Scheduled runs, defect fixes and split children are not read. **This increases cost** (in trials, about 50,000 to 330,000 tokens per work).

- **Order:** it assigns a priority (high, medium, low). The reason appears in `priority_reason` of `GET /works/<id>`. A `priority` specified by a person takes precedence.
- **Dependencies:** if a work cannot proceed without the changes of another work, it waits for it (`guessed` of `depends_on` is `true`). Since this is the model's guess, if the dependency ends without being merged, it **starts without being canceled**. The same applies if it is not settled after waiting 7 days.
- **Splitting:** with `merge: auto`, a size that does not fit in one pull request is split into 2 to 5. The parent becomes `waiting` (`waiting_for` is `children`), and the children appear in `parts`. No approval of the split is asked.
  - Children are made one at a time in order. The next child starts after the previous one is merged (it appears as `guessed` in `depends_on`). If the previous one ends without being merged, it starts without waiting.
  - Children do not ask people questions. A request that needs a person to decide something is not split.
  - When all children are done, the model checks whether anything remains. If so, it adds children (once at most).
  - If a person closes a child's pull request or cancels a child, it is not redone: the parent fails and the remaining children are stopped too.
  - If all children have finished and it has been waiting on open pull requests for 6 hours, it [notifies](#notices-to-people).
  - If started from an issue, the children's pull requests do not say `Closes`. When finished, the result is written on the issue. **A person closes the issue.**
  - To stop after splitting, cancel the parent with `POST /works/<parent ID>/cancel`. The children stop too. **Removing the label from the issue or assigning someone does not stop the children.**
  - Each child counts toward the daily count.
- A work whose triage fails starts with medium priority, no dependencies and no split.
- `splits` (number of split works per state) and `replans` (number of times children were added) of `GET /status` show how far they got.

#### Handling CI results

After opening a pull request, it checks the GitHub Actions results every 2 minutes. While waiting, it uses neither a Workspace nor the LLM and proceeds with other works. The result appears in `ci` of `GET /works/<id>`.

| `ci` | Meaning | Work state |
|---|---|---|
| `passed` | Everything passed | `succeeded` |
| `failed` | Still fails after fixing, or the agent found nothing to fix (`ci_failed`) | `failed` |
| `none` | Nothing has run 10 minutes after the push. Includes the case of skips only | `succeeded` |
| `not_run` | Did not start, was canceled, or is waiting for human approval (such as a payment failure) | `succeeded` |
| `timed_out` | Did not finish 6 hours after the push. For a re-run, 6 hours from its start | `succeeded` |
| `unreadable` | Cannot read the result. The token lacks `Actions: Read`, or there are too many runs | `succeeded` |
| `superseded` | Someone else added commits to the branch or moved it | `succeeded` |

- **`succeeded` does not mean CI passed.** Look at `ci` before merging.
- When a job actually ran and failed, the log is passed to the agent to fix it, and a commit is added to the same pull request. At most twice. Up to 3 failed jobs, and for each only the 12KiB of log up to the failure is passed.
- After fixing, the repository checks are run too and the pull request description is rewritten. Anything a person added to the description is lost.
- When the same workflow ran several times on the same commit, it counts as failed if any run failed. For a transient failure, re-run the failed run in the GitHub UI rather than starting a new one.
- If the pull request is merged or closed while waiting, the work ends there. If it was in the middle of fixing, nothing is added.
- Only GitHub Actions is looked at; results of other CI services are not.

#### Answering questions

When the request text alone cannot settle something and the choice greatly changes the result, the agent asks a question and ends its run. The work becomes `waiting` (`waiting_for` is `human`), the Workspace is deleted, and other works proceed meanwhile.

```sh
curl http://127.0.0.1:8081/works/<id>          # the last entry of questions is the one to answer
curl -H 'Content-Type: application/json' -d '{"answer":"<answer>"}' \
  http://127.0.0.1:8081/works/<id>/questions/<number>/answer
```

- When answered, it continues in a new conversation, carrying over the changes so far and the agent's notes.
- If not answered within 7 days, it fails (`no_answer`). This failure does not count in "3 failures in a row".
- At most 3 questions per work. After that, the agent decides by itself and writes it in the summary.
- **An answer cannot permit a rejected change.** Changes to `.github/` or `protectedPaths` fail whatever the answer says.
- Questions are text written by the model. Injected instructions could make it ask for secrets. **Do not write secrets in answers.** Answers are sent to the LLM and remain in the Database.
- For works started from an issue, the question is also commented on that issue. **You can answer with a comment on the issue.**
  - Any comment written after the question by someone who can write to the repository is **treated as the answer regardless of its content.** Comments from others and bots are ignored. Discuss after answering, or elsewhere.
  - It polls at intervals of at least 2 minutes. What has been written by then (up to 10 comments) is combined into one answer. Edits and additions after receipt are not reflected. Comments of a person given write access later may go unread for about 30 minutes.
  - It does not time out before reading comments written before the deadline. If GitHub stays unreadable for a day after the deadline, it fails.
  - On public repositories, both questions and answers are public.
- Questions of works started from the API are not notified. Check `GET /status`.

#### Notices to people

In the following cases it comments on the issue "agent-orchestrator: notices" of the target repository. The app creates the issue when it first notifies.

| Notice | What the person does |
|---|---|
| New works stopped (3 failures in a row, or a key was rejected) | Fix the cause and `POST /resume` |
| The queue wait exceeded 6 hours | See what is running with `GET /works` |
| The daily limit was reached and works are waiting | Nothing. It continues the next day (UTC) |
| [Stopped looking for defects](#finding-defects-by-itself) | Check the proposals and pull requests, then `POST /resume` |
| Failed a [split task](#triage-and-splitting-of-tasks) | Check the children with `GET /works/<id>`, and request again if the rest is needed |
| A split task has been waiting 6 hours or more for a child's pull request | Merge it. If not needed, close it (the whole task fails) |

- **To receive notifications, Subscribe to this issue with an account other than the app's.** If you use your own PAT for the app, notifications are expected not to arrive because they are treated as your own actions (not verified).
- The same kind of notice is sent at most once a day (UTC). If it continues, it is sent again the next day. If it stops again after `POST /resume`, it notifies even on the same day.
- A person stopping it with `POST /pause` is not notified. Time while stopped and while waiting for the daily limit does not count toward waiting time.
- Notices are sent even while a work is running. If it cannot write to GitHub, it retries every 15 minutes. Works proceed meanwhile. The log says `a person has to know`.
- Only fixed sentences, counts and work IDs are written. Request texts and failure reasons are not.
- The issue may be closed. It still comments on the same issue after closing. If deleted or moved, a new one is created.
- On public repositories, once the issue exists, use Lock conversation so that others cannot write. The app, having write access, can still comment.
- **While the app itself stays down, it cannot notify.**

The failure reason appears in `error` of `GET /works/<id>`. Since it can contain the request text or command output, only the kind (`failure_code`) is logged.

### What is stored

The Database stores request texts, questions and answers, agent notes, states, results, token usage, and who started, canceled and answered (`X-Minerva-Principal-Id`; `github:<account>` for issue comments). Strings identical to configured secrets are erased before saving, but other secrets written in request texts remain. Finished works are deleted after 90 days (change with `WORK_RETENTION_DAYS`, 1 to 3650; dependencies of unfinished works are kept), and daily counts and token numbers are kept for 1 year. Changes at the time of a question and changes put in a pull request are placed in `works/<work ID>/` on the Volume and deleted about 1 hour after the work finishes. They are not visible from Workspaces.

Even if the Database is restored from a backup, the GitHub branch and pull request are checked before starting, so the same work does not get two pull requests. The schema is updated at startup. To go back to a previous version, restore from a backup taken before the update.

### Limits

Per-work limits can be changed in the Config. A work that reaches a limit fails. Counts and tokens are counted over the whole work including retries.

| Variable | Default | Range |
|---|---|---|
| `AGENT_MAX_STEPS` | 50 | Number of LLM calls. 1 to 500 |
| `AGENT_MAX_TOKENS` | 1000000 (5000000 for `claude`) | Total tokens of all calls. 1 to 100000000 |
| `AGENT_MAX_DURATION` | 45m | Time the agent works in one run, including checks and fixes. 1m to 50m |
| `LLM_CONTEXT_TOKENS` | 100000 | Number of tokens the model accepts in one call (input plus output). 32000 to 10000000. Not used with `claude` |

With `openai`, when the conversation is expected to exceed three quarters of `LLM_CONTEXT_TOKENS`, old tool outputs and old replies to `finish` (such as check failures) are omitted to reduce it to half. Instructions, the request, tool calls and the most recent reply to `finish` are not omitted (argument errors and "nothing was changed" replies do not count as most recent, and are not omitted). The model can reread omitted tool outputs but not replies to `finish`. The size is an estimate, so do not set it larger than the smallest limit among `LLM_MODEL`, `REVIEW_MODEL` and `PLAN_MODEL`. A work still rejected by the LLM fails, and `error` shows the estimated size sent (`failure_code` is `context_limit` if it is known to be over the limit).

There are also limits per day (UTC). Reaching them does not fail works; they wait as `queued` until the next day.

| Variable | Default | Range |
|---|---|---|
| `DAILY_MAX_WORKS` | 10 | Number of works started per day. 1 to 1000 |
| `DAILY_MAX_TOKENS` | 10000000 | Total tokens used per day, including retries and CI fixes. At least `AGENT_MAX_TOKENS` and at most 10000000000 |

Works are not stopped midway. **A work starts only if all the tokens one work could use fit in what remains today**, so it begins waiting before the limit is reached. With the default `claude`, nothing starts once today's usage exceeds 5 million. For a work whose continuation was moved to the next day, `error` shows the reason and `not_before` the time it resumes.

### Concurrency

| Variable | Default | Range |
|---|---|---|
| `MAX_CONCURRENT_WORKS` | 1 | Number of works run at once. At least 1 |
| `MAX_CONCURRENT_UNASKED_WORKS` | 1 | Of those, the number of unrequested works (defect search, and defect fixes without a human change request yet). 1 to `MAX_CONCURRENT_WORKS` |
| `MAX_WORKSPACES` | `MAX_CONCURRENT_WORKS`+1 | Number of Workspaces created at once (total across all works). At least `MAX_CONCURRENT_WORKS`+1 |
| `MAX_CONCURRENT_WORKS_PER_POD` | `MAX_CONCURRENT_WORKS` | Of those, the number one process runs. 1 to `MAX_CONCURRENT_WORKS`. Limits the memory of one process when running multiple processes |

Increasing it is not necessarily for throughput. With `MAX_CONCURRENT_WORKS=2`, a person's request can start even while a defect fix is running. Check the following before increasing it.

- **Daily limits:** a running work is considered to reserve the remainder of the per-work limit. With the initial values (10 million per day, 5 million per `claude` work), after using even a little that day the next often cannot start. Raise `DAILY_MAX_TOKENS` or lower `AGENT_MAX_TOKENS`.
- **Workspace Quota (always calculate it):** the app creates at most `MAX_WORKSPACES` Workspaces at once. **Make that many, together with the app and the Database, fit in the Environment's Quota.** Subtract anything else in the same Environment that uses Quota.
  - A running work keeps the Workspace for the agent while creating one for checks (and, if `generated` is used, then one for verifying generation). If there is no room, it waits inside the app. The waiting time is included in `AGENT_MAX_DURATION`, and exceeding it fails the work (also counted in 3 failures in a row). For repositories whose checks take long, increase `MAX_WORKSPACES` within the Quota or extend `AGENT_MAX_DURATION`.
  - Agent Workspaces never exceed `MAX_WORKSPACES`-1, so works never deadlock waiting for each other. If there is room, checks run in parallel.
  - The default Quota (4.15 CPU, of which the app and Database use 0.25) fits 3 `medium` (1 CPU) Workspaces (up to 2 works), or 7 `small` (0.5 CPU) (up to 6). Quotas other than CPU have not been checked with these numbers.
  - **Setting a number that does not fit the Quota can cause mutual waiting.** A work that times out after about 5 minutes without being able to create a Workspace is redone from the start.
  - If the app stops midway, leftover Workspaces use Quota, without being counted, until they are cleaned up.
- **Memory:** expect it to be roughly proportional to the number and leave headroom. The maximum when running 2 and 3 works on a small repository was about 500 MiB, but reviews did not overlap in either, and the maximum with overlap is not measured (there is also a measurement of about 630 MiB for one work).
- **LLM usage limits:** the same key or token is used simultaneously.

**Multiple processes:** works can be shared between multiple processes using the same Database and Volume. The number of works, the number of Workspaces, auto-merge and writes to the shared repository are protected by the Database, and periodic processing is done by only one process. The app's Volume is ReadWriteMany, so specifying `scaling` on the Application of the [manifest](deploy/manifest.yaml) runs it with multiple replicas (set `minReplicas` and `maxReplicas` to the same number). On a version change, all replicas stop before the new version starts. The differences are:

- Cancelling a work running in another process does not stop it immediately; it stops after at most about 1 minute.
- One process uses up to 7 Database connections (`DATABASE_PLAN_NANO` allows 20, so up to 2 replicas).
- Connect to the Database directly. Locks do not work through a transaction-mode pooler.

Setting `name <email address>` in `COMMIT_SIGNOFF` adds a `Signed-off-by` line to commits. Use it on repositories whose CI checks DCO. The commit author remains `agent-orchestrator`, so checks that also require a match with the author do not pass.

The LLM must be an OpenAI-compatible `chat/completions` that supports tool calls (`tools`) and returns `usage`. Set `LLM_BASE_URL` to the endpoint of the region where you created the API key, and `LLM_MODEL` to a model available there.

### Running with the `claude` command (for self-development)

With `AGENT_ENGINE=claude`, the `claude` command drives the agent instead of an LLM API. The Application image needs `claude`. The image of [deploy/app.Dockerfile](deploy/app.Dockerfile) does not include it, so pass `--claude` to [deploy/build-images.sh](deploy/build-images.sh) to build the image of [deploy/claude.Dockerfile](deploy/claude.Dockerfile) (`agent-orchestrator-claude`). This image is not distributed.

| Variable | Description |
|---|---|
| `AGENT_ENGINE` | `openai` (default) or `claude` |
| `LLM_MODEL` | Model name passed to `claude` |
| `REVIEW_MODEL` | Model name used for [AI review](#ai-review). `LLM_MODEL` if omitted |
| `PLAN_MODEL` | Model name used to [find defects](#finding-defects-by-itself). The fixing work uses `LLM_MODEL`. `LLM_MODEL` if omitted |
| `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_API_KEY` | Exactly one of them. The app does not start with both |

`LLM_BASE_URL` and `LLM_API_KEY` are not needed. `CLAUDE_CODE_OAUTH_TOKEN` is only for using your own account, in your own environment, for your own work. Cached tokens are counted toward the token limit too, so the default of `AGENT_MAX_TOKENS` is 5 million.

The manifest's memory limit (512 MiB) is not enough. During [AI review](#ai-review) two `claude` processes run at once, so change the `resources` of the Application as follows (on a small repository the maximum including review was about 630 MiB, measured every 3 seconds; not measured on large repositories).

```yaml
spec:
  resources:
    requests: {cpu: 100m, memory: 512Mi}
    limits: {cpu: "1", memory: 2Gi}
```

`claude` runs in a form where the app's files, environment variables and processes are not visible ([internal/confine](internal/confine/confine.go)). In environments where ordinary users cannot create namespaces, it stops without starting. It works in the platform's gVisor. It does not work with Docker's default settings.

When you change the version of `claude` (`CLAUDE_VERSION` and sha512 of `claude.Dockerfile`) or the arguments passed, run the following tests both locally and inside gVisor. No account is needed.

```sh
TEST_REAL_CLAUDE=1 TEST_CONFINE=1 go test ./apps/agent-orchestrator/internal/agent ./apps/agent-orchestrator/internal/confine ./apps/agent-orchestrator/cmd/agent-eval
```

### Handling change requests

When a pull request review is submitted with **Request changes**, the agent adds commits to the same pull request to fix it. It reads the review body and the line comments.

- It responds only to Request changes from people who can write to the repository. Comment, Approve and ordinary non-review comments do nothing.
- You cannot send Request changes on your own pull request. If you run with a PAT, change to a [GitHub App](#github-app).
- It polls at intervals of at least 2 minutes, for 14 days after the work finishes. Requests made while waiting for CI results are answered after the results are out.
- Requests since the last look are combined into one round regardless of how many people (10, up to 32KiB in total; the rest in the next round). Requests of people who approved afterwards are dropped.
- It does not respond while new works are stopped (`POST /pause`, 3 failures in a row and so on). It responds after resuming.
- After fixing, checks and CI verification are redone and the result is commented on the pull request. Check it and review again.
- At most 5 times per pull request. Beyond that, it comments once that it cannot respond.
- **Each time, it can use as many `AGENT_MAX_STEPS` and `AGENT_MAX_TOKENS` as a new work.** It counts toward the daily token limit but not the daily count.
- If the agent does not understand the instruction, it asks in a pull request comment. Answer with an ordinary comment on the pull request.
- It does not touch a branch after a person has added commits to it.

### Target repository settings

If `.agent-orchestrator.yaml` is placed at the top of the default branch of the target repository, checks are run when the agent declares it is finished. Output of failed checks is returned to the agent for fixing. If they are not fixed within the limit, it fails and no pull request is created.

```yaml
checks:
  - name: test
    run: ./scripts/check.sh test
    paths: ["**/*.go", go.mod]   # run only when a matching file changed; always run if omitted
    timeout: 5m                  # default 10m, max 30m
maxFixAttempts: 2                # number of fix attempts. default 2, max 5
protectedPaths:                  # reject runs that change these
  - scripts/check.sh
testPaths: ["**/*_test.go"]      # changed or deleted existing files are listed in the pull request
instructions:                    # instructions passed to the agent. AGENTS.md if omitted, otherwise CLAUDE.md
  - docs/agent-rules.md
review: true                     # AI review. false disables it
triage: true                     # decide the order before starting and split large tasks ("Triage and splitting of tasks" below)
generated:                       # files produced by commands ("Generated files" below)
  paths: ["gen/**"]
  run: ./scripts/generate.sh
merge: manual                    # with auto, the app merges pull requests that meet the conditions ("Auto-merge" below)
schedules:                       # works started at set times ("Scheduled runs" below)
  - name: update-docs
    at: "03:00"
    issue: Fix README descriptions that contradict the code
planning:                        # find and fix defects in the code ("Finding defects by itself" below)
  at: "18:00"
```

- Checks run in a new Workspace separate from the one the agent used. It has no network. Put language tools and dependencies in `WORKSPACE_IMAGE`. At least two Workspaces are used at once (`MAX_WORKSPACES` in [concurrency](#concurrency)).
- Choose the Workspace size with `WORKSPACE_PLAN`: `small` (default; 0.5 CPU, 512 MiB), `medium` (1 CPU, 1 GiB), `large` (4 CPU, 8 GiB; the default Quota is not enough). Without enough memory, a check stops before finishing and fails with "a check could not be run to its end". For compiled languages such as Go, use `medium` or larger. Putting a pre-built cache in the image makes checks faster.
- If there is a mistake in the file, it fails before calling the LLM. Without the file, no checks are run and the pull request says "No checks".
- When a check cannot be run to the end, for example due to a timeout, it fails without attempting a fix.
- Paths are relative to the top of the repository. `**` matches any number of levels, and matching a directory matches everything under it.
- Passing checks does not mean it is correct. Check in the pull request list that tests have not been weakened. The checked code runs in the same Workspace as the checks, so it can also fake success. This is not a mechanism that stops malicious code.

To make the checks the same as GitHub Actions, call the same script from both. Only the environment setup differs.

```yaml
# .github/workflows/ci.yml
steps:
  - uses: actions/checkout@v7
  - uses: actions/setup-go@v7
  - run: ./scripts/check.sh test
```

Besides check scripts, it is a good idea to add to `protectedPaths` files that run on developers' machines: `.vscode/`, `.husky/`, `.pre-commit-config.yaml`, `.envrc` and so on.

#### Generated files

Code generation output has many lines, which cannot be reviewed as it is and exceeds the auto-merge limit. If you write the **target files** and the **command that produces them** in `generated`, files that match after regeneration are excluded from review and limits. Any language or tool is fine. If not written, everything is looked at as before.

```yaml
generated:
  paths: ["gen/**", "**/*.pb.go"]   # files this command produces
  run: ./scripts/generate.sh        # run at the top of the repository
  timeout: 10m                      # default 10m, max 30m
```

- After checks pass, it runs in another new Workspace. Changed target files are **restored to the state of the merge destination** (added files are deleted), then the command runs and the contents are compared file by file. Only regular files that match are excluded. If the command does nothing, nothing is excluded.
- Non-matching files, deleted files, renames, executable files (including ones originally executable) and files over 4MiB are treated like other files. A command failure or timeout, or failure to create the generation Workspace, does not fail the work (nothing is excluded).
- Generation and comparison may use up to half of the remaining run time. If exceeded, it proceeds without excluding anything.
- Names of excluded files are written in the pull request (up to 50).
- Files that are no longer targets in the default branch settings at merge time are counted again.
- The Workspace has no network. Put generation tools in `WORKSPACE_IMAGE`. Differing versions will not match. Generation whose contents change on every run (such as writing dates) will not match either.

**Caution: keep the agent from changing what `run` executes.** Put the files that determine generation settings, scripts and tool versions in `protectedPaths`. Do not use generation that builds and runs code of the repository. Otherwise, the generator side can be rewritten to slip in content nobody reads. The app cannot detect this.

#### AI review

After checks pass and before opening the pull request, a model reads the diff in **a new conversation separate from the agent's**. It is done even on repositories without the file. `review: false` disables it.

- What is passed: the request (including answers and change requests), the diff from the base commit (only names for generated files that matched after regeneration) and the repository instructions. The title, summary, commit messages and notes written by the agent are not passed (the text of questions asked before an answer is).
- The reviewer can only read the diff and the repository; it cannot run commands or write.
- `critical` and `major` findings are returned to the agent to fix (up to twice). Findings not fixed and `minor` findings are written in the pull request body.
- If the findings could not be fixed (limits, check failure and so on), the change before the fix that passed the checks is submitted together with the findings.
- If no result is obtained due to step, token or time limits, the pull request is opened with "could not be reviewed" in the body. LLM outages and authentication failures are handled as at other times.
- **What review uses also counts toward the work's `AGENT_MAX_STEPS` and `AGENT_MAX_TOKENS`.** One review is up to 30 steps. When little remains for fixing, findings are written in the body instead of being returned.
- The model can be changed with `REVIEW_MODEL`. `LLM_MODEL` if omitted.
- **There are both misses and wrong findings.** It can also be fooled by instructions mixed into the diff. It is not a substitute for approval.

#### Auto-merge

With `merge: auto` in the settings file, the app merges pull requests that meet all conditions. The default is `manual`, where a person merges.

**Do not use it on the following repositories.**

- Merging goes straight to production. Since the merge also serves as deployment approval, a person should do it.
- CI that runs on push to main uses secrets without approval. With auto-merge, code no person has seen runs in main's CI. Put secrets in a GitHub Environment and require human approval.

The app cannot detect either of these.

**Ruleset settings** (connected with a GitHub App; verified on a public personal repository on 2026-12-28). Create two, and do not put the app in either Bypass list.

| | Other than main | main |
|---|---|---|
| Targets | All branches, excluding `agent/*` and `main` | `main` |
| Rules | Restrict creations, Restrict updates, Restrict deletions | Require a pull request before merging (0 approvals), Require status checks to pass, Restrict deletions, Block force pushes |
| Bypass list | Repository admin | Repository admin if needed |

- **Add at least one required check.** Without one, it does not merge. Required checks of branch protection (classic branch protection) cannot be read, so define them with a Ruleset.
- Required checks must always run on pull requests. If a path filter can prevent one from running, it stays waiting.
- The tag ruleset of the "Ruleset" section above is used as it is.
- Checks execute the code of the pull request. **This is not a mechanism that stops malicious code.**
- When connected with a PAT, it does not merge if the PAT owner is in the Bypass list (`rules_bypassed`).

**Conditions.** If even one is missing it does not merge, and writes the reason in `merge_note` of `GET /works/<id>` and in the result comment (for works not started from an issue, in the pull request).

| `merge_note` | Reason |
|---|---|
| `no_checks` | None of the checks in the settings file ran |
| `no_review` | AI review is disabled, or no result was obtained |
| `review_findings` | `critical` or `major` findings remain in the review |
| `partly_reviewed` | The diff exceeds 48KiB or contains non-text files, so the reviewer may not have seen all of it |
| `tests_removed` | A file matching `testPaths` was deleted or renamed |
| `made_draft` | A person returned it to Draft after the app removed Draft |
| `ci_not_passed` | The pull request's CI is not `passed` |
| `too_large` | 21 or more files, 501 or more changed lines, or a file whose body cannot be read (such as binaries). Generated files that matched after regeneration are not counted |
| `changes_requested` | A change request from someone with write access remains (it remains until they approve) |
| `no_required_checks` | main has no required checks |
| `rules_bypassed` | This app can merge while bypassing the Ruleset |
| `base_not_passing` | CI at the tip of main has failed or does not finish |
| `conflict` | It conflicts with main |
| `blocked` | GitHub does not allow the merge (approval required and so on) |
| `branch_changed` | The pull request differs from what was inspected |
| `merging_stopped` | Auto-merge is stopped |

- **Changes that weaken test contents are not stopped by these conditions.** Only AI review looks at that. Without `testPaths`, test deletion is not stopped either.
- To stop an auto-merge, return the PR to Draft or send Request changes.
- The merge is done by squash, specifying the SHA of the inspected commit. If commits were added afterwards, GitHub rejects it.
- A Draft PR has its Draft removed after the other conditions are met and is merged at the next look. If it turns out it will not be merged after removal, it is returned to Draft.
- `merge: auto` is read from the default branch's file at merge time. Returning it to `manual` also affects works in progress.
- If `COMMIT_SIGNOFF` is set, `Signed-off-by` is added to the merge commit too.

**After the merge.** It watches CI on main. Only workflows started by the push to main are looked at (ones started by schedules or comments are not counted).

- If it passes, nothing happens. On repositories where nothing ran on the previous commit either, nothing happens.
- If a failed workflow did not pass on the previous commit, the cause is considered impossible to isolate.
- If workflows for push to main have `paths` filters, merging a change that runs nothing can stop auto-merge about 10 minutes later (if something ran on the previous commit).
- If it failed and passed on the previous commit, it creates a pull request that reverts the change (`agent/revert-<work ID>`) and **stops auto-merge**. The revert pull request is not merged automatically.
- If it was already failing on the previous commit, nothing happens.
- When the cause cannot be isolated (no previous result, CI does not start, does not finish, cannot be read) or it cannot be reverted (the same file changed later), auto-merge is stopped without reverting.
- The stop is written in [notices to people](#notices-to-people). After fixing main, resume with `POST /resume`.
- `merging_stopped` of `GET /status` is the reason for the stop. Results are counted by `merged`, `merged_unedited` (number merged without a person requesting changes or adding commits), `auto_merged` and `reverted`.

#### Scheduled runs

Requests written in `schedules` become works at set times. **Each start costs money.** Check the [daily limits](#limits) first.

```yaml
schedules:
  - name: update-docs          # lowercase letters, digits, hyphens. up to 50 characters
    at: "18:00"                # UTC. 3 a.m. Japan time
    days: [mon, thu]           # sun mon tue wed thu fri sat. daily if omitted
    issue: |
      Fix README descriptions that contradict the code.
```

- Up to 10 schedules, each request text up to 16KiB. **Anyone who can write to the repository can add schedules.** The agent cannot change this settings file.
- The default branch settings are read at intervals of at least 2 minutes. Times that arrive while a work is running are accepted, but start after a [slot](#concurrency) is free.
- **If the previous work has not finished or its pull request is still open, that run is skipped.** Merging or closing the pull request lets it start from the next time.
- Runs missed while stopped are started only once, together. New schedules, and schedules whose time or days changed, do not start past runs.
- If there is nothing to fix, it succeeds without creating a pull request.
- Works that were started can be identified by `schedule` in `GET /works`. Failures are not written to GitHub (the [notice](#notices-to-people) when it stops after 3 failures in a row still arrives).
- The queue is up to 10 together with works started from issues. It waits until there is room.
- If the settings have a mistake, neither schedules nor other works start (it appears in the log).

#### Finding defects by itself

With `planning` in the settings file, it reads the code at set times, looks for defects, **and fixes them and opens pull requests without being asked by a person.** Without it, nothing happens. **It costs money.** Check the [daily limits](#limits) first.

```yaml
planning:
  at: "18:00"              # UTC. 3 a.m. Japan time
  days: [mon, thu]         # daily if omitted
  paths: [services, pkg]   # directories to look at. the whole repository if omitted
```

- One run looks at only one place. Directories are split into groups of 150 files or less and looked at in order. Places unchanged since the last look are skipped. Directories starting with `.` are not looked at.
- One run proposes at most 3. **There are misses.** Serious ones are not guaranteed to appear.
- The model used for searching can be changed with `PLAN_MODEL`. `LLM_MODEL` if omitted. Fixing the found defects uses `LLM_MODEL`.
- A measured example (`claude-sonnet-5-6`, 94 files, once): about 2.78 million tokens. The fixing works cost extra.
- **With `openai`, it is expected to fail before producing proposals with the default limits** (not measured). The example above reached about 1 million tokens at step 8. Raise `AGENT_MAX_TOKENS` or narrow `paths` to small directories.
- **With `openai`, if the model's limit is larger than 100,000, also raise `LLM_CONTEXT_TOKENS`** ([limits](#limits)). Otherwise, in planning that reads many files, read files are omitted and rereading may increase (not measured).
- One planning run and one fixing work each count toward the [daily count](#limits). **The daily token limit is shared with works requested by people.** Since a work starts only when the limit for one work remains, with default values, works requested by people may wait until the next day after planning and fixing.
- Found defects become works as they are (`kind` in `GET /works` is `defect`). No issue is created. The fixing side writes a failing test first and, if it cannot reproduce it, ends without changing anything. **The app does not enforce this order.**
- **The pull requests are not auto-merged** (even with `merge: auto`). The model may regard something that is not a defect as one, so read before merging. Close it if not needed. A closed proposal is not proposed again.
- Fixing works have low priority and do not ask people questions. If there is nothing to change, they end successfully without a pull request.
- While there are 5 unfinished or with open pull requests, it does not search.
- If people close 5 or more of the last 10 pull requests, it stops searching and [notifies](#notices-to-people). Other works continue. Resume with `POST /resume`. Check `planning_stopped` and `proposals` of `GET /status`.
- It stops the same way if 5 proposals in a row fail to become pull requests, or if planning fails 3 times in a row. Failures of planning and defect fixes are not counted in the "3 failures in a row" that stops other works (if a key is rejected, everything stops).
- **On public repositories, a pull request fixing a vulnerability shows anyone the defect before it is fixed.** Do not use it if you do not want that to be public.

##### Also proposing refactorings (off by default)

With `refactoring: true` in `planning`, the same single reading proposes refactorings in addition to defects, and fixes them and opens pull requests ([ADR-0189](../../docs/adr/0189-agent-orchestrator-may-also-refactor-unasked.md)).

```yaml
planning:
  at: "18:00"
  refactoring: true
```

- The targets are duplicated processing that would have to be changed together when fixing, and places where branching on the same thing is scattered across functions. It is instructed not to propose matters of taste, naming, or changes that only move things.
- The 3 per run are shared with defects, and defects come first.
- **The diff is limited to 20 files and 500 lines (total of additions and deletions, excluding `generated`).** Changes to non-text files are not allowed. If exceeded, it is made to fix it, and beyond `maxFixAttempts` it fails without opening a pull request (`failure_code` is `refused`). This also applies to fixes of review findings. It does not apply after a person requests changes on the pull request.
- **The pull requests are not auto-merged.** No questions are asked. If it judges there is no value, it ends successfully without changing anything.
- The app does not verify that behavior is unchanged. The repository checks and the person reading the pull request verify it. Test changes are listed in the pull request.
- **The stop conditions (ratio of closed ones, run of proposals not becoming pull requests) are shared with defects.** If refactorings keep being closed, defect search stops too.
- Put the new key into `main` only after deploying an app version that supports it. An older version rejects the whole settings file on an unknown key.

#### Instructions for the AI

The top-level `AGENTS.md`, otherwise `CLAUDE.md`, is read from the default branch and passed to the agent every time (up to 64KiB; exceeding it fails). `@filename` in `CLAUDE.md` is followed one level only. For ones in lower levels, only their location is told.

If `instructions` is written, the listed files are passed **instead of the default**, in the order written (up to 20, 64KiB in total including imports). To pass `AGENTS.md` too, list it. Patterns cannot be used. If a listed file is missing or is a link, it fails before calling the LLM.

The agent is not allowed to change the files passed. Files imported by a `CLAUDE.md` that is not passed are not covered, so write them in `protectedPaths` to protect them.

**Hooks, permission settings, MCP and subagents of Claude Code and the like are not used.** Rules enforced by hooks are not carried over, so rewrite them as `checks` or `protectedPaths`.

### What is sent to the LLM

The following is sent to the configured LLM endpoint: the request body, questions and answers, instructions such as `AGENTS.md` and check commands, the diff of the change (AI review), files read by the agent and reviewer, commands run and their output, output of failed checks, and parts of failed CI job logs. If secrets appear in CI logs and GitHub did not mask them, they are sent too. The model decides which files to read, so treat it as **possibly sending the whole repository**.

Before using it, check in the endpoint's terms whether sent content is used for training and how long it is retained.

### Unsuitable tasks

Tasks that add or update dependencies are out of scope. Workspaces have no network and cannot fetch dependencies not in the image.

### Changes that go into a pull request

The agent's commits are not carried over; only the final contents become one commit (author `agent-orchestrator`). When fixing CI failures, commits are added one by one. Limits such as size apply to the whole diff from the base commit, not only what was added. A run containing any of the following changes fails and pushes nothing.

- Adding, changing or deleting anything under `.github/`
- Adding, changing, deleting or renaming AI tool settings. Rejected at any level, case-insensitively: `AGENTS.md`, `AGENTS.override.md`, `CLAUDE.md`, `CLAUDE.local.md`, `GEMINI.md`, `.claude/`, `.agents/`, `.codex/`, `.gemini/`, `.cursor/`, `.cursorrules`, `.mcp.json`
- Adding, changing, deleting or renaming `.agent-orchestrator.yaml` and files matching its `protectedPaths`
- Changing, deleting or renaming instruction files passed to the agent (those listed in `instructions`, and those imported by `CLAUDE.md` with `@filename`)
- Paths over 4096 bytes
- Adding or changing symbolic links and submodules. Changing `.gitmodules`
- Changes over 100 files, files over 1MiB, or changed files totalling over 8MiB

If other open pull requests change the same files, their numbers are written in the body (as of the last push; the newest 100 are looked at). It does not stop.

The title and summary are written by the model. They are processed so that mentions, issue references and `[skip ci]` do not take effect, and the summary is put in a code block. If creating the pull request fails after the push, the branch remains (its name appears in the work's error). Repositories where Draft cannot be used fail here (possible depending on private repositories and plans; not verified).

## Replacing the version

When you change the app (instructions, tools, engine), compare with the previous version before replacing it. **A person approves the replacement.** This procedure has not been tried end to end yet (the comparison in 1 and deploying and starting in 2 were verified; the end-to-end of 2 and step 3 are not). Model changes cannot be compared with this tool.

1. **Compare with evaluation tasks.** Run twice under the same conditions and put them side by side ([evaluation tools](../../scripts/orchestrator-eval/README.md)).

   ```sh
   python3 scripts/orchestrator-eval/run.py --ref <commit of the current version> --model <model> --token-file <file> <CASE>...
   python3 scripts/orchestrator-eval/run.py --ref <commit of the new version> --model <model> --token-file <file> --keep-image <CASE>...
   python3 scripts/orchestrator-eval/compare.py <directory of the earlier result> <directory of the later result>
   ```

   - `<CASE>` is the name of an evaluation task; specify the same ones both times.
   - **It costs money.** One task uses hundreds of thousands to millions of tokens.
   - A difference from running one task once does not decide good or bad. Re-run tasks whose judgment changed.
   - It only tells whether the tasks can be solved inside a container with the `claude` engine. **Changes to the standard engine (`openai`) cannot be measured.** Check the flow through Workspaces, work storage and pull requests with the following.

2. **Deploy the new version to another Project and check end to end.** Follow the [setup](#setup) above. Build the image by checking out the commit of the new version and running [deploy/build-images.sh](deploy/build-images.sh).
   - **Do not point it at the same target repository as the current version.** Issues, scheduled runs, defect-search plans and auto-merge are decided by the settings file of the target repository. If two look at the same repository, both start the same work. Use a trial repository.
   - The Database is separate per Project. Do not connect to the current version's Database. The new version updates the schema at startup and it cannot be reverted.

3. **Replace the current version.** A person decides after seeing the results.
   1. Stop new works with `POST /pause` and wait until there is no `running` among `works` of `GET /status`.
   2. Take a backup with `minerva databases backups create agent-orchestrator --project <project> --environment <environment> --wait`.
   3. Build the image of the new version, write the digest in the manifest and apply.
   4. Check `/healthz` and `GET /status`, then resume with `POST /resume`.

   Going back to the previous version requires more than reverting the image. Restore the Database from the backup taken before the replacement and reconnect it. Records after the replacement are lost.

## Development

```sh
go test ./apps/agent-orchestrator/...
```

The tests of `internal/workdb` start Postgres with Docker. To use a running Postgres, set `MINERVA_TEST_POSTGRES_URL` to the URL of a role that can create databases.

Apache-2.0. It does not import `pkg/` or `services/` of this repository.
