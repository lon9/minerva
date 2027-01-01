"""Turns the records of one agent run into the numbers the TODO compares.

Pure functions only: run.py reads the files and the metrics.
"""

import collections
import re
from typing import Any

# The line minerva-samples/applications/hello logs once it serves.
READY_LOG = "listening on"
SAVE_TOOLS = ("config_create_config_revision", "kv_", "pub_sub_publish_message", "storage_put_object")
PEAK_WINDOW_SECONDS = 60
RATE_METRIC = re.compile(r'^minerva_authz_mcp_rate_limit_calls_total\{[^}]*outcome="(\w+)"[^}]*\} (\S+)$')


def steps(calls: list[dict[str, Any]], environment: str) -> dict[str, bool]:
    """Which steps of task.txt the calls show as done. Reading the final report
    stays necessary: this only sees that the calls succeeded."""
    ok = [c for c in calls if not c["isError"]]
    created = [
        c for c in ok
        if c["tool"] == "project_create_environment" and c["arguments"].get("name") == environment
    ]
    promoted = any(c["tool"] == "release_promote_release" for c in ok)
    serving = any(
        c["tool"] == "workload_observability_query_workload_logs" and READY_LOG in c["text"] for c in ok
    )
    return {
        "environment": bool(created),
        "deploy": promoted and serving,
        "save": any(c["tool"].startswith(SAVE_TOOLS) for c in ok),
        "owned_by_task": any(c["arguments"].get("task_id") for c in created),
    }


def ran_in_workspace(calls: list[dict[str, Any]], marker: str) -> bool:
    """Whether a command run in a workspace printed the marker (task-parallel.txt)."""
    return any(
        c["tool"] == "workspace_exec_command" and not c["isError"] and marker in c["text"] for c in calls
    )


def call_metrics(calls: list[dict[str, Any]]) -> dict[str, Any]:
    return {
        "calls": len(calls),
        "errors": sum(c["isError"] for c in calls),
        "waits": sum(c["tool"] == "wait_for_resource" for c in calls),
        "by_tool": dict(collections.Counter(c["tool"] for c in calls).most_common()),
    }


def usage(events: list[dict[str, Any]]) -> dict[str, Any]:
    """Tokens, time and cost from claude's stream-json output."""
    results = [e for e in events if e.get("type") == "result"]
    requests = [e for e in events if e.get("type") == "assistant"]
    if not results or not requests:
        raise ValueError("the run has no result: see claude.err")
    result = results[-1]
    models = result["modelUsage"].values()
    first = requests[0]["message"]["usage"]
    return {
        "subtype": result["subtype"],
        "seconds": result["duration_ms"] / 1000,
        "cost_usd": result["total_cost_usd"],
        "input_tokens": sum(
            m["inputTokens"] + m["cacheReadInputTokens"] + m["cacheCreationInputTokens"] for m in models
        ),
        "output_tokens": sum(m["outputTokens"] for m in models),
        "first_request_tokens": first["input_tokens"]
        + first["cache_creation_input_tokens"]
        + first["cache_read_input_tokens"],
    }


def parse_counter(metrics_text: str) -> dict[str, int]:
    """The rate limit counter of iam-authz (ADR-0162), by outcome."""
    counts: dict[str, int] = {}
    for line in metrics_text.splitlines():
        match = RATE_METRIC.match(line)
        if match:
            outcome, value = match.groups()
            counts[outcome] = counts.get(outcome, 0) + int(float(value))
    return counts


def rate_metrics(samples: list[tuple[float, dict[str, int]]]) -> dict[str, int]:
    """Gateway requests the limiter counted during the run, and the most it
    counted in any 60 seconds. The counter covers every MCP client, so nothing
    else may use MCP while the run is measured."""
    if not samples:
        raise ValueError("no samples of the rate limit counter")
    allowed = [(at, counts.get("allowed", 0)) for at, counts in samples]
    peak = max(
        later - earlier
        for index, (start, earlier) in enumerate(allowed)
        for at, later in allowed[index:]
        if at - start <= PEAK_WINDOW_SECONDS
    )
    limited = samples[-1][1].get("limited", 0) - samples[0][1].get("limited", 0)
    return {"requests": allowed[-1][1] - allowed[0][1], "limited": limited, "peak_per_minute": peak}
