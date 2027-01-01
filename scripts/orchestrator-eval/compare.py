#!/usr/bin/env python3
"""Sets the results of two runs of run.py side by side, to compare two versions of the agent.

    python3 scripts/orchestrator-eval/compare.py OLD_DIR NEW_DIR

The directories are those run.py prints. Runs under other conditions than the version of the agent are
refused. Exits with 1 unless every case is the same or better. One run of a case says little: run
those that changed again before a person decides.
"""
import json
import pathlib
import sys

# What has to be equal for the difference to be that of the version.
CONDITIONS = ("model", "steps", "tokens", "duration", "ambiguous", "claude")


def read(directory):
    path = pathlib.Path(directory) / "run.json"
    if not path.exists():
        raise SystemExit(f"{directory}: no run.json, so it is not known how it was run")
    return json.loads(path.read_text())


def result_of(directory, name):
    path = pathlib.Path(directory) / name / "result.json"
    return json.loads(path.read_text()) if path.exists() else None


def change(old, new, wanted):
    # A case that was not judged has no result: it is neither solved nor failed.
    if old is None or new is None or old.get("issue") != new.get("issue"):
        return "not compared"
    if any(r["verdict"].startswith("does not build") for r in (old, new)):
        return "look at it"
    before, after = old["verdict"] == wanted, new["verdict"] == wanted
    if before == after:
        return "same"
    return "better" if after else "worse"


def compare(old_directory, new_directory):
    old, new = read(old_directory), read(new_directory)
    if differ := [f"{k} ({old.get(k)} and {new.get(k)})" for k in CONDITIONS if old.get(k) != new.get(k)]:
        raise SystemExit("the runs differ in more than the version: " + ", ".join(differ))
    wanted = "asked" if old["ambiguous"] else "solved"
    rows = []
    for name in sorted({*old["cases"], *new["cases"]}):
        before, after = result_of(old_directory, name), result_of(new_directory, name)
        rows.append({"case": name, "change": change(before, after, wanted), "old": before, "new": after})
    return rows


def cell(result):
    if result is None:
        return "-"
    used = [f"{result[k]:.0f}{unit}" for k, unit in (("steps", " steps"), ("tokens", " tokens"), ("seconds", "s"))
            if k in result]
    limit = [f"ended by the limit of {result['limit']}"] if result.get("limit") else []
    return ", ".join([result["verdict"], *used, *limit])


def version(directory):
    run = read(directory)
    return run["commit"][:9] + (" with uncommitted changes" if run["dirty"] else "")


def main():
    if len(sys.argv) != 3:
        raise SystemExit(__doc__)
    old, new = sys.argv[1:]
    rows = compare(old, new)
    print(f"old: {version(old)}\nnew: {version(new)}\n")
    print("| case | change | old | new |\n|---|---|---|---|")
    for row in rows:
        print(f"| `{row['case']}` | {row['change']} | {cell(row['old'])} | {cell(row['new'])} |")
    return 0 if all(row["change"] in ("same", "better") for row in rows) else 1


if __name__ == "__main__":
    sys.exit(main())
