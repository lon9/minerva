"""Runs several agents at once under one parent Task and reports what they shared.

usage: parallel.py --subject PRINCIPAL_ID --project PROJECT_ID [--agents 3] [options]

What it measures that a single run (run.py) cannot: the rate limits under load
(ADR-0162), child Tasks under a parent, and whether closing the
parent cleans up everything the agents made.
"""

import argparse
import json
import pathlib
import sys
import threading
import time
from typing import Any

import kind
import run
import summarize

HERE = run.HERE
CLOSE_TIMEOUT_SECONDS = 240
POLL_SECONDS = 3


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--subject", required=True, help="principal id to act as (minerva iam whoami)")
    parser.add_argument("--project", required=True, help="Project id with the GitHub App connected")
    parser.add_argument("--agents", type=int, default=3)
    parser.add_argument("--model", default="claude-sonnet-5-5")
    parser.add_argument("--budget-usd", default="2", help="spending cap for each agent")
    parser.add_argument("--keep", action="store_true", help="do not close the parent Task")
    args = parser.parse_args()
    args.tool_search = False  # runs stay comparable with run.py
    return args


def list_tasks(token: dict[str, Any], project: str) -> list[dict[str, Any]]:
    return kind.project_call(token, "ListTasks", {"projectId": project, "pageSize": 100}).get("tasks", [])


def agent_environments(token: dict[str, Any], project: str, prefix: str) -> list[dict[str, Any]]:
    reply = kind.project_call(token, "ListEnvironments", {"projectId": project})
    return [e for e in reply.get("environments", []) if e["name"].startswith(prefix)]


def prepare_token(args: argparse.Namespace, out: pathlib.Path, index: int) -> None:
    directory = out / f"agent-{index}"
    directory.mkdir()
    kind.write_token(str(directory / "token.json"), kind.mint_mcp(args.subject, f"agent-{index}"))


def run_one(args: argparse.Namespace, out: pathlib.Path, index: int, parent: str, prefix: str) -> None:
    name = f"agent-{index}"
    directory = out / name
    prompt = (HERE / "task-parallel.txt").read_text().format(
        agent_count=args.agents, agent_name=name, project_id=args.project,
        parent_task_id=parent, environment=f"{prefix}-{index}")
    try:
        run.run_agent(args, prompt, directory)
    finally:
        (directory / "token.json").unlink(missing_ok=True)


def agent_summary(out: pathlib.Path, index: int, prefix: str) -> dict[str, Any]:
    directory = out / f"agent-{index}"
    calls = run.read_jsonl(directory / "calls.jsonl")
    events = run.read_jsonl(directory / "run.jsonl")
    summary: dict[str, Any] = {
        "agent": f"agent-{index}",
        "steps": {
            **summarize.steps(calls, f"{prefix}-{index}"),
            "workspace": summarize.ran_in_workspace(calls, f"{prefix}-{index}"),
        },
        "child_task": any(
            c["tool"] == "project_create_task" and not c["isError"]
            and c["arguments"].get("parent_task_id") for c in calls),
        **summarize.call_metrics(calls),
    }
    try:
        summary.update(summarize.usage(events))
    except ValueError as err:
        summary["usage_error"] = str(err)
    results = [e for e in events if e.get("type") == "result"]
    (directory / "report.md").write_text((results[-1].get("result", "") if results else "") + "\n")
    return summary


def close_and_wait(token: dict[str, Any], project: str, parent: str, prefix: str) -> dict[str, Any]:
    """Closes the parent and waits for the child Tasks and Environments to go."""
    started = time.monotonic()
    kind.project_call(token, "CloseTask", {"taskId": parent})
    deadline = started + CLOSE_TIMEOUT_SECONDS
    while True:
        open_tasks = [t for t in list_tasks(token, project)
                      if t.get("parentTaskId") == parent and not t.get("closeTime")]
        left = agent_environments(token, project, prefix)
        if not open_tasks and not left:
            return {"seconds": round(time.monotonic() - started), "left_tasks": 0, "left_environments": []}
        if time.monotonic() > deadline:
            return {"seconds": CLOSE_TIMEOUT_SECONDS, "left_tasks": len(open_tasks),
                    "left_environments": [e["name"] for e in left]}
        time.sleep(POLL_SECONDS)


def remove_leftovers(token: dict[str, Any], project: str, prefix: str) -> None:
    """Deletes only the Environments this run named, when the Task cleanup left them."""
    for found in agent_environments(token, project, prefix):
        kind.project_call(token, "DeleteEnvironment", {
            "projectId": project, "environmentId": found["environmentId"]})


def main() -> None:
    args = parse_args()
    out = run.REPOSITORY / "tmp" / "agent-eval" / ("parallel-" + time.strftime("%Y%m%d-%H%M%S"))
    out.mkdir(parents=True)
    prefix = "pe-" + time.strftime("%m%d%H%M%S")

    with kind.port_forward("hydra", "svc/hydra-admin", kind.HYDRA_ADMIN_PORT, 4445), \
            kind.port_forward("iam", "deploy/iam-authz", kind.METRICS_PORT, 8080):
        console = kind.mint(args.subject, kind.CONSOLE_CLIENT)
        parent = kind.project_call(console, "CreateTask", {
            "projectId": args.project, "description": f"agent-eval parallel {prefix}",
            "ttlSeconds": 3600}).get("taskId", "")
        if not parent:
            sys.exit("the parent Task was not created")
        print(f"parent Task: {parent}")

        for index in range(1, args.agents + 1):
            prepare_token(args, out, index)

        sampler = run.Sampler()
        sampler.sample()
        sampler.start()
        threads = [threading.Thread(target=run_one, args=(args, out, i, parent, prefix))
                   for i in range(1, args.agents + 1)]
        try:
            for thread in threads:
                thread.start()
            for thread in threads:
                thread.join()
        finally:
            sampler.done.set()
            sampler.join()
            sampler.sample()

        console = kind.mint(args.subject, kind.CONSOLE_CLIENT)
        children = [t for t in list_tasks(console, args.project) if t.get("parentTaskId") == parent]
        summary: dict[str, Any] = {
            "parent_task": parent, "model": args.model,
            "agents": [agent_summary(out, i, prefix) for i in range(1, args.agents + 1)],
            "child_tasks": len(children),
            "rate_limit": summarize.rate_metrics(sampler.samples),
        }
        if args.keep:
            summary["cleanup"] = "skipped (--keep)"
        else:
            summary["cleanup"] = close_and_wait(console, args.project, parent, prefix)
            remove_leftovers(console, args.project, prefix)
        summary["total_cost_usd"] = round(sum(a.get("cost_usd", 0) for a in summary["agents"]), 2)
        (out / "summary.json").write_text(json.dumps(summary, ensure_ascii=False, indent=2) + "\n")
        print(json.dumps(summary, ensure_ascii=False, indent=2))
        print(f"\nfiles: {out}")


if __name__ == "__main__":
    main()
