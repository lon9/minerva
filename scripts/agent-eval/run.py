"""Runs the representative scenario once against the Kind stack and reports it.

usage: run.py --subject PRINCIPAL_ID --project PROJECT_ID [options]
"""

import argparse
import json
import os
import pathlib
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
from typing import Any

import kind
import summarize

HERE = pathlib.Path(__file__).resolve().parent
REPOSITORY = HERE.parent.parent
SAMPLE_SECONDS = 2
# Deletion of an Environment is asynchronous.
CLEANUP_TIMEOUT_SECONDS = 180


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--subject", required=True, help="principal id to act as (minerva iam whoami)")
    parser.add_argument("--project", required=True, help="Project id with the GitHub App connected")
    parser.add_argument("--model", default="claude-sonnet-5-5")
    parser.add_argument("--budget-usd", default="3")
    parser.add_argument("--tool-search", action="store_true", help="leave tool search on in the client")
    parser.add_argument("--task", default="task.txt",
                        help="instruction file in this directory ({project_id} and {environment} are filled in)")
    parser.add_argument("--local-app", help="directory copied into the run's folder as the agent's working "
                        "directory ({workdir} in the task); turns on file tools and a few shell commands")
    parser.add_argument("--read-only", action="store_true", help="consent to read access only (use case 6)")
    parser.add_argument("--sa-credentials", help="file with a ServiceAccount client_id/client_secret: run unattended as that ServiceAccount (use case 7)")
    parser.add_argument("--var", action="append", default=[], metavar="KEY=VALUE",
                        help="extra {KEY} for the task text (repeatable)")
    parser.add_argument("--keep", action="store_true", help="do not delete the run's Environment")
    return parser.parse_args()


class Sampler(threading.Thread):
    """Reads the rate limit counter while the agent runs."""

    def __init__(self) -> None:
        super().__init__(daemon=True)
        self.samples: list[tuple[float, dict[str, int]]] = []
        self.done = threading.Event()

    def sample(self) -> None:
        counts = summarize.parse_counter(kind.metrics_text())
        self.samples.append((time.monotonic(), counts))

    def run(self) -> None:
        while not self.done.wait(SAMPLE_SECONDS):
            try:
                self.sample()
            except OSError as err:  # one missed sample must not end the sampling
                print(f"rate limit counter not read: {err}", file=sys.stderr)


# What an agent with local source may run: pack and upload code, nothing that reaches minerva.
LOCAL_TOOLS = "Bash,Read,Edit,Write,Glob,Grep"
LOCAL_SHELL = ["Bash(tar:*)", "Bash(curl:*)", "Bash(sha256sum:*)", "Bash(wc:*)", "Bash(ls:*)", "Bash(rm:*)"]


def run_agent(args: argparse.Namespace, prompt: str, out: pathlib.Path) -> None:
    server = {
        "type": "stdio", "command": sys.executable,
        "args": ["-B", str(HERE / "relay.py"), str(out / "token.json"), str(out / "calls.jsonl")],
    }
    (out / "mcp.json").write_text(json.dumps({"mcpServers": {"minerva": server}}))
    command = [
        "claude", "-p", prompt, "--model", args.model,
        "--mcp-config", str(out / "mcp.json"), "--strict-mcp-config",
        "--tools", local_tools(args), "--allowedTools", "mcp__minerva", *(LOCAL_SHELL if args.local_app else []),
        "--setting-sources", "project,local", "--disable-slash-commands",
        *(["--permission-mode", "acceptEdits"] if args.local_app else []),
        "--output-format", "stream-json", "--verbose", "--max-budget-usd", args.budget_usd,
    ]
    env = {**os.environ, "ENABLE_TOOL_SEARCH": "true" if args.tool_search else "false"}
    # An empty directory (or the copy of the app), so no project instructions reach the agent.
    with tempfile.TemporaryDirectory() as empty, open(out / "run.jsonl", "w") as stdout, \
            open(out / "claude.err", "w") as stderr:
        code = subprocess.run(command, cwd=out / "app" if args.local_app else empty, env=env, stdin=subprocess.DEVNULL,
                              stdout=stdout, stderr=stderr, check=False).returncode
    if code != 0:
        print(f"claude exited with {code}", file=sys.stderr)


def local_tools(args: argparse.Namespace) -> str:
    names = [LOCAL_TOOLS] if args.local_app else []
    if args.tool_search:
        names.append("ToolSearch")
    return ",".join(names)


def environments(token: dict[str, Any], project: str, name: str) -> list[dict[str, Any]]:
    reply = kind.project_call(token, "ListEnvironments", {"projectId": project})
    return [e for e in reply.get("environments", []) if e["name"] == name]


def cleanup(token: dict[str, Any], project: str, name: str) -> None:
    """Deletes the Environment this run created, and nothing else."""
    for found in environments(token, project, name):
        request = {"projectId": project, "environmentId": found["environmentId"]}
        try:
            kind.project_call(token, "DeleteEnvironment", request)
        except urllib.error.HTTPError as e:
            # A protected Database blocks the delete (HTTP 400): leave it for the Task to report.
            print(f"could not delete Environment {name}: HTTP {e.code}: {e.read().decode()[:200]}")
            return
    deadline = time.monotonic() + CLEANUP_TIMEOUT_SECONDS
    while environments(token, project, name):
        if time.monotonic() > deadline:
            raise RuntimeError(f"Environment {name} is still being deleted")
        time.sleep(SAMPLE_SECONDS)


def read_jsonl(path: pathlib.Path) -> list[dict[str, Any]]:
    if not path.exists():
        return []
    return [json.loads(line) for line in path.read_text().splitlines() if line]


def report_run(args: argparse.Namespace, out: pathlib.Path, environment: str, left: bool,
               samples: list[tuple[float, dict[str, int]]]) -> None:
    calls = read_jsonl(out / "calls.jsonl")
    events = read_jsonl(out / "run.jsonl")
    summary = {
        "environment": environment,
        "model": args.model,
        "tool_search": args.tool_search,
        "steps": summarize.steps(calls, environment),
        "left_environment": left,
        **summarize.call_metrics(calls),
        **summarize.usage(events),
        "rate_limit": summarize.rate_metrics(samples),
    }
    (out / "summary.json").write_text(json.dumps(summary, ensure_ascii=False, indent=2) + "\n")
    report = [e for e in events if e.get("type") == "result"][-1].get("result", "")
    (out / "report.md").write_text(report + "\n")
    print(json.dumps(summary, ensure_ascii=False, indent=2))
    print(f"\nfiles: {out}")


def main() -> None:
    args = parse_args()
    stamp = time.strftime("%Y%m%d-%H%M%S")
    environment = "agent-eval-" + time.strftime("%m%d%H%M%S")
    out = REPOSITORY / "tmp" / "agent-eval" / stamp
    out.mkdir(parents=True)
    if args.local_app:
        shutil.copytree(args.local_app, out / "app")
    prompt = (HERE / args.task).read_text().format(
        project_id=args.project, environment=environment, workdir=out / "app",
        **dict(v.split("=", 1) for v in args.var))

    with kind.port_forward("hydra", "svc/hydra-admin", kind.HYDRA_ADMIN_PORT, 4445), \
            kind.port_forward("iam", "deploy/iam-authz", kind.METRICS_PORT, 8080):
        kind.write_token(str(out / "token.json"), kind.mint_service_account(args.sa_credentials) if args.sa_credentials
                         else kind.mint_mcp(args.subject, access="read" if args.read_only else "write"))
        sampler = Sampler()
        sampler.sample()
        sampler.start()
        try:
            run_agent(args, prompt, out)
        finally:
            sampler.done.set()
            sampler.join()
            sampler.sample()
            (out / "token.json").unlink()

        console = kind.mint(args.subject, kind.CONSOLE_CLIENT)
        left = bool(environments(console, args.project, environment))
        try:
            report_run(args, out, environment, left, sampler.samples)
        finally:
            # Also when the report fails, e.g. after a run that ended without a result.
            if left and not args.keep:
                cleanup(console, args.project, environment)
                print(f"deleted the Environment the agent left: {environment}")


if __name__ == "__main__":
    main()
