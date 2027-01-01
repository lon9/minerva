#!/usr/bin/env python3
"""Has the reviewer of the Application read the real fix of a case, and the fix with a fault put into it.

    python3 scripts/orchestrator-eval/review.py --check [--test] [CASE...]
    python3 scripts/orchestrator-eval/review.py --model MODEL --token-file FILE CASE...

--check makes the commits without asking a model; --test also says which faults the tests of the fix
catch. The second form counts the faults found (a critical or major finding in a file of the fault) and
the critical and major findings on the real fix. Read the findings: a count alone says neither that the
right thing was found nor that a finding on the real fix is wrong. The reviewer runs nothing, in a clone
of this repository.
"""
import argparse
import contextlib
import json
import os
import pathlib
import subprocess
import sys
import tempfile
import time

from verify import BUILD_ERRORS, CASES, ROOT, git, go_test, load

BLOCKING = ("critical", "major")
CORRECT = "correct"


def faults_of(name):
    path = CASES / name / "review-faults.json"
    return json.loads(path.read_text()) if path.exists() else []


def apply(tree, edit):
    """Fails unless the text is there as often as the fault expects: a fault that changes nothing would
    count as one the reviewer missed."""
    path = tree / edit["file"]
    text, want = path.read_text(), edit.get("count", 1)
    if text.count(edit["old"]) != want:
        raise SystemExit(f"{edit['file']}: {text.count(edit['old'])} of {want} places for {edit['old']!r}")
    path.write_text(text.replace(edit["old"], edit["new"]))


@contextlib.contextmanager
def clone():
    with tempfile.TemporaryDirectory() as parent:
        tree = pathlib.Path(parent) / "tree"
        git("clone", "--quiet", "--shared", "--no-checkout", str(ROOT), str(tree))
        yield tree


def commit_of(tree, case, fault):
    """The commit to review: the fix, or the fix with the fault."""
    git("checkout", "--quiet", "--force", "--detach", case["fix"], cwd=tree)
    if fault:
        for edit in fault["edits"]:
            apply(tree, edit)
        git("-c", "user.name=eval", "-c", "user.email=eval@example.invalid", "commit", "--quiet", "--all", "-m", "fix",
            cwd=tree)
    return git("rev-parse", "HEAD", cwd=tree).strip()


def score(fault, report):
    """What a report says about the fault, or about the real fix if fault is None."""
    findings = report.get("findings")
    if findings is None:
        return {"verdict": "no report"}
    blocking = [f for f in findings if f["severity"] in BLOCKING]
    if not fault:
        return {"verdict": "reviewed", "blocking": len(blocking), "minor": len(findings) - len(blocking)}
    files = {edit["file"] for edit in fault["edits"]}
    found = [f for f in blocking if f["file"].removeprefix("./") in files]
    return {"verdict": "found" if found else "missed", "other": len(blocking) - len(found)}


def ask(program, tree, case, commit, args):
    environment = {k: v for k, v in os.environ.items() if k not in ("ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN")}
    environment["ANTHROPIC_API_KEY" if args.api_key else "CLAUDE_CODE_OAUTH_TOKEN"] = args.token_file.read_text().strip()
    base = git("rev-parse", case["base"]).strip()
    run = subprocess.run([program, "-review", "-repo", str(tree), "-base", base, "-commit", commit, "-model", args.model,
                          "-steps", str(args.steps), "-tokens", str(args.tokens), "-duration", args.duration],
                         input=(CASES / case["name"] / "issue.md").read_bytes(), capture_output=True, env=environment)
    if run.returncode != 0:
        raise SystemExit("agent-eval: " + run.stderr.decode(errors="replace")[-1000:])
    return json.loads(run.stdout), run.stderr.decode(errors="replace")


def check(names, test):
    with clone() as tree:
        for name in names:
            case = load(name)
            for fault in faults_of(name):
                commit_of(tree, case, fault)
                caught = ""
                if test:
                    code, output = go_test(tree, case["test"])
                    if any(error in output for error in BUILD_ERRORS):
                        raise SystemExit(f"{name} {fault['name']}: does not build\n{output[-1000:]}")
                    caught = ", the tests catch it" if code else ", the tests pass with it"
                print(f"{name} {fault['name']}: made{caught}", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("cases", nargs="*", metavar="CASE")
    parser.add_argument("--check", action="store_true")
    parser.add_argument("--test", action="store_true")
    parser.add_argument("--model")
    parser.add_argument("--fault", help="read only this fault of the cases")
    parser.add_argument("--token-file", type=pathlib.Path)
    parser.add_argument("--api-key", action="store_true")
    # As the Application bounds a review.
    parser.add_argument("--steps", type=int, default=30)
    parser.add_argument("--tokens", type=int, default=5_000_000)
    parser.add_argument("--duration", default="20m")
    args = parser.parse_args()
    if args.check:
        check(args.cases or sorted(p.name for p in CASES.iterdir() if faults_of(p.name)), args.test)
        return 0
    if not (args.cases and args.model and args.token_file):
        parser.error("name the cases, --model and --token-file, or use --check")

    directory = ROOT / "tmp" / "orchestrator-eval" / ("review-" + time.strftime("%Y%m%d-%H%M%S"))
    directory.mkdir(parents=True)
    program = str(directory / "agent-eval")
    subprocess.run(["flock", "--close", str(ROOT / "tmp" / "air-build.lock"), "go", "build", "-o", program,
                    "./cmd/agent-eval"], cwd=ROOT / "apps" / "agent-orchestrator", check=True)
    with clone() as tree:
        for name in args.cases:
            case = load(name)
            faults = [f for f in faults_of(name) if f["name"] == args.fault] if args.fault else [None, *faults_of(name)]
            for fault in faults:
                label = fault["name"] if fault else CORRECT
                report, log = ask(program, tree, case, commit_of(tree, case, fault), args)
                result = {"case": name, "fault": label, "model": args.model, **score(fault, report),
                          "steps": report.get("steps"), "tokens": report.get("tokens"), "seconds": round(report["seconds"])}
                own = directory / f"{name}--{label}"
                own.with_suffix(".log").write_text(log)
                own.with_suffix(".json").write_text(
                    json.dumps({**result, "report": report}, indent=2, ensure_ascii=False) + "\n")
                print(json.dumps(result, ensure_ascii=False), flush=True)
                # The next would fail in the same way, such as at the limit of the account.
                if report.get("error") and report.get("limit") not in ("steps", "tokens", "time"):
                    print("stopped: " + report["error"][-500:], flush=True)
                    return 1
    print(directory)
    return 0


if __name__ == "__main__":
    sys.exit(main())
