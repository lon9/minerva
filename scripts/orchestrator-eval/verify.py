#!/usr/bin/env python3
"""Checks that every case can be judged: its tests fail before the fix and pass with it.

    python3 scripts/orchestrator-eval/verify.py [CASE...]

It runs code that people wrote and merged, so it runs on the host. A model's work must not be run
like this. The builds are run one after another, under the lock of the other Go builds.
"""
import json
import pathlib
import subprocess
import sys
import tempfile
import time

HERE = pathlib.Path(__file__).resolve().parent
ROOT = HERE.parent.parent
CASES = HERE / "cases"
MODULE_FILES = ("go.mod", "go.sum", "go.work", "go.work.sum")
# Without its fix a test may wait for ever. That counts as a failure.
TEST_TIMEOUT = "60s"
BUILD_ERRORS = ("[build failed]", "[setup failed]")


def git(*args, cwd=ROOT):
    return subprocess.run(["git", *args], cwd=cwd, check=True, capture_output=True, text=True).stdout


def load(name):
    case = json.loads((CASES / name / "case.json").read_text())
    changed = git("diff-tree", "--no-commit-id", "--name-only", "-r", case["fix"]).split()
    tests = [p for p in changed if p.endswith("_test.go")]
    if not tests:
        raise SystemExit(f"{name}: the fix has no test")
    return {**case, "name": name, "base": case["fix"] + "^", "tests": tests}


def modules(commit):
    """What the workspace image has to hold for the commit."""
    return tuple(git("rev-parse", f"{commit}:{f}").strip()[:9] for f in MODULE_FILES)


def go_test(tree, arguments):
    lock = ROOT / "tmp" / "air-build.lock"
    lock.parent.mkdir(exist_ok=True)
    run = subprocess.run(["flock", "--close", str(lock), "go", "test", "-p", "2", "-count=1", "-timeout", TEST_TIMEOUT, *arguments],
                         cwd=tree, capture_output=True, text=True)
    return run.returncode, run.stdout + run.stderr


def verify(tree, case):
    git("checkout", "--quiet", "--force", case["base"], cwd=tree)
    git("clean", "-fdq", cwd=tree)
    git("checkout", "--quiet", case["fix"], "--", *case["tests"], cwd=tree)
    code, output = go_test(tree, case["test"])
    if code == 0:
        return "BAD: the tests pass without the fix"
    if any(error in output for error in BUILD_ERRORS):
        return "BAD: the tests do not compile without the fix\n" + output[-1500:]
    failed = sorted({line.split()[2] for line in output.splitlines() if line.startswith("--- FAIL:")})
    failed += ["(timed out)"] if "panic: test timed out" in output else []
    git("checkout", "--quiet", "--force", case["fix"], cwd=tree)
    code, output = go_test(tree, case["test"])
    if code != 0:
        return "BAD: the tests fail with the fix\n" + output[-1500:]
    return "ok, fails before: " + ", ".join(failed)


def main():
    cases = [load(name) for name in sys.argv[1:] or sorted(p.name for p in CASES.iterdir())]
    bad = 0
    with tempfile.TemporaryDirectory() as parent:
        tree = pathlib.Path(parent) / "tree"
        git("worktree", "add", "--quiet", "--detach", str(tree), cases[0]["base"])
        try:
            for case in cases:
                start = time.monotonic()
                result = verify(tree, case)
                bad += result.startswith("BAD")
                print(f"{case['name']} ({time.monotonic() - start:.0f}s, modules {' '.join(modules(case['base']))}): {result}",
                      flush=True)
        finally:
            git("worktree", "remove", "--force", str(tree))
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
