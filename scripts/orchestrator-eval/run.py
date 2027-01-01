#!/usr/bin/env python3
"""Has the agent work on the cases, each in a container without network, and judges the work.

    python3 scripts/orchestrator-eval/run.py --solution [CASE...]        # no agent: the real fix
    python3 scripts/orchestrator-eval/run.py --model MODEL --token-file FILE [--ambiguous] CASE...

The first form checks the image and the judging: every case must be solved. The second one uses the
Claude account or API key of the token (--api-key for a key). Results go to
tmp/orchestrator-eval/<time>/. With --ref, the agent is that of the commit, not of the working tree;
compare.py sets two runs side by side.
"""
import argparse
import contextlib
import hashlib
import io
import json
import os
import pathlib
import subprocess
import sys
import tarfile
import tempfile
import time

from verify import BUILD_ERRORS, CASES, ROOT, git, load

IMAGE = "minerva-orchestrator-eval"
DOCKERFILE = "deploy/images/workspace-dev/Dockerfile"
CONTEXT = ["go.work", "go.work.sum", *(f"{d}{f}" for d in ("", "proto/paas/", "sdk/go/", "apps/agent-orchestrator/")
                                       for f in ("go.mod", "go.sum"))]
# The image runs as a workspace does: as this user, in a directory it owns.
WORKSPACE = "\nRUN chown 65532:65532 /workspace\nUSER 65532\n"
JUDGE_TIMEOUT = "10m"
# What agent-eval is built from.
SOURCES = ("apps/agent-orchestrator", "sdk/go", "proto/paas", "go.work", "go.work.sum")
GIT = ["git", "-C", "repo", "-c", "user.name=eval", "-c", "user.email=eval@example.invalid"]


def docker(*args, data=None, check=True):
    run = subprocess.run(["docker", *args], input=data, capture_output=True)
    if check and run.returncode != 0:
        raise RuntimeError(f"docker {args[0]}: {run.stderr.decode(errors='replace')[-1000:]}")
    return run


def extract(ref, directory):
    """The whole tree of the commit: a module is built with go.work and those it replaces."""
    tree = subprocess.run(["git", "archive", ref], cwd=ROOT, check=True, capture_output=True).stdout
    subprocess.run(["tar", "-xf", "-", "-C", str(directory)], input=tree, check=True)


def build_program(ref, program):
    """Builds agent-eval of the commit, or of the working tree without one. The cases, the image and
    the judging stay those of the working tree."""
    lock = ROOT / "tmp" / "air-build.lock"
    with tempfile.TemporaryDirectory() if ref else contextlib.nullcontext(ROOT) as tree:
        if ref:
            extract(ref, tree)
        subprocess.run(["flock", "--close", str(lock), "go", "build", "-o", str(program), "./cmd/agent-eval"],
                       cwd=pathlib.Path(tree) / "apps" / "agent-orchestrator", check=True)
    usage = subprocess.run([str(program), "-h"], capture_output=True, text=True).stderr
    if missing := missing_flags(usage):
        raise SystemExit(f"agent-eval of {ref} has no -{', -'.join(missing)}: it is too old to be run")


def missing_flags(usage):
    known = {line.split()[0] for line in usage.splitlines() if line.startswith("  -")}
    return sorted(flag for flag in ("container", "model", "steps", "tokens", "duration") if f"-{flag}" not in known)


def conditions(args, cases):
    """What compare.py needs to know of a run."""
    commit = git("rev-parse", "--verify", f"{args.ref or 'HEAD'}^{{commit}}").strip()
    dirty = not args.ref and bool(git("status", "--porcelain", "--", *SOURCES).strip())
    claude = None if args.solution else subprocess.run(["claude", "--version"], check=True, capture_output=True,
                                                       text=True).stdout.strip()
    return {"commit": commit, "dirty": dirty, "model": "solution" if args.solution else args.model,
            "steps": args.steps, "tokens": args.tokens, "duration": args.duration, "ambiguous": args.ambiguous,
            "claude": claude, "cases": [c["name"] for c in cases]}


def build_image(base):
    """The modules are those of the case's commit: the current ones may not do for it."""
    archive = io.BytesIO()
    with tarfile.open(fileobj=archive, mode="w") as tar:
        files = {name: git("show", f"{base}:{name}") for name in CONTEXT}
        files["Dockerfile"] = git("show", f"{base}:{DOCKERFILE}") + WORKSPACE
        for name, content in files.items():
            info = tarfile.TarInfo(name)
            info.size = len(content.encode())
            tar.addfile(info, io.BytesIO(content.encode()))
    print("building the image", flush=True)
    if subprocess.run(["docker", "build", "--quiet", "-t", IMAGE, "-"], input=archive.getvalue()).returncode != 0:
        raise SystemExit("the image was not built")


@contextlib.contextmanager
def container(case):
    """A container with the repository as it was before the fix, as one commit: the history would
    show nothing of the fix, but later commits must not be there."""
    name = docker("run", "--detach", "--rm", "--init", "--network", "none", "--cap-drop", "ALL",
                  "--security-opt", "no-new-privileges", "--memory", "8g", "--cpus", "8", "--pids-limit", "4096",
                  IMAGE, "sleep", "infinity").stdout.decode().strip()
    try:
        tree = subprocess.run(["git", "archive", case["base"]], cwd=ROOT, check=True, capture_output=True).stdout
        docker("exec", name, "mkdir", "repo")
        docker("exec", "-i", name, "tar", "-xf", "-", "-C", "repo", data=tree)
        docker("exec", name, "git", "init", "--quiet", "repo")
        docker("exec", name, *GIT, "add", "--all", "--force")
        docker("exec", name, *GIT, "commit", "--quiet", "-m", "base")
        docker("exec", name, *GIT, "tag", "eval-base")
        # So that the agent can commit, as in the Application.
        docker("exec", name, *GIT, "config", "user.name", "agent-orchestrator")
        docker("exec", name, *GIT, "config", "user.email", "agent@example.invalid")
        yield name
    finally:
        docker("rm", "--force", name, check=False)


def judge(case, patch, log):
    """Runs the tests of the fix over the work, in a container the agent never saw."""
    if not patch.strip():
        return "nothing changed"
    with container(case) as name:
        docker("exec", "-i", name, *GIT, "apply", "--binary", "-", data=patch)
        tests = subprocess.run(["git", "archive", case["fix"], "--", *case["tests"]], cwd=ROOT, check=True,
                               capture_output=True).stdout
        docker("exec", "-i", name, "tar", "-xf", "-", "-C", "repo", data=tests)
        code, output = run_tests(name, case)
        own = [f for f in added_tests(patch) if f not in case["tests"]]
        if code != 0 and own and any(error in output for error in BUILD_ERRORS):
            # The agent's own tests clash with those of the fix, such as in the name of a type.
            docker("exec", "-w", "/workspace/repo", name, "rm", "--", *own)
            code, again = run_tests(name, case)
            output += "\n=== without the tests the agent added: " + " ".join(own) + "\n" + again
    log.write_text(output)
    if code == 0:
        return "solved"
    return "does not build: look at it" if any(error in output.split("\n=== ")[-1] for error in BUILD_ERRORS) else "not solved"


def run_tests(name, case):
    run = docker("exec", "-w", "/workspace/repo", name, "go", "test", "-count=1", "-timeout", JUDGE_TIMEOUT,
                 *case["test"], check=False)
    return run.returncode, (run.stdout + run.stderr).decode(errors="replace")


def added_tests(patch):
    """The test files the patch makes."""
    lines = patch.decode(errors="replace").splitlines()
    return [after.split(" b/", 1)[1] for after, mode in zip(lines, lines[1:])
            if after.startswith("diff --git ") and mode.startswith("new file") and after.endswith("_test.go")]


def work(case, args, directory):
    """Has the agent work and returns what it changed, with how the run went."""
    environment = {k: v for k, v in os.environ.items() if k not in ("ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN")}
    environment["ANTHROPIC_API_KEY" if args.api_key else "CLAUDE_CODE_OAUTH_TOKEN"] = args.token_file.read_text().strip()
    with container(case) as name:
        with open(directory / "agent.log", "wb") as log:
            run = subprocess.run([args.program, "-container", name, "-model", args.model, "-steps", str(args.steps),
                                  "-tokens", str(args.tokens), "-duration", args.duration],
                                 input=issue_file(case, args.ambiguous).read_bytes(), stdout=subprocess.PIPE,
                                 stderr=log, env=environment, check=True)
        # Fails if the container is gone: the run then says nothing about the agent.
        docker("exec", name, *GIT, "add", "--all")
        patch = docker("exec", name, *GIT, "diff", "--cached", "--binary", "eval-base").stdout
    result = json.loads(run.stdout)
    result.update(last_step((directory / "agent.log").read_text()))
    return patch, result


def issue_file(case, ambiguous):
    return CASES / case["name"] / ("ambiguous.md" if ambiguous else "issue.md")


def verdict_of(result, judged):
    """Work that ended with a question is not done, so its tests say nothing. judged judges it."""
    return "asked" if result.get("question") else judged()


def engine_failed(result):
    """Whether the run ended for a reason that is not the agent's, such as the account's limit."""
    return bool(result.get("error")) and result.get("limit") not in ("steps", "tokens", "time") \
        and "without calling finish" not in result["error"]


def last_step(log):
    """What was used is in the log also when the run failed."""
    steps = [json.loads(line) for line in log.splitlines() if '"msg":"agent step"' in line]
    return {"steps": steps[-1]["step"], "tokens": steps[-1]["tokens"]} if steps else {}


def solution(case):
    files = git("diff-tree", "--no-commit-id", "--name-only", "-r", case["fix"]).split()
    rest = [f for f in files if f not in case["tests"]]
    return subprocess.run(["git", "diff", "--binary", case["base"], case["fix"], "--", *rest], cwd=ROOT, check=True,
                          capture_output=True).stdout


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("cases", nargs="*", metavar="CASE")
    parser.add_argument("--solution", action="store_true")
    parser.add_argument("--model")
    parser.add_argument("--token-file", type=pathlib.Path)
    parser.add_argument("--api-key", action="store_true")
    parser.add_argument("--ambiguous", action="store_true", help="give the agent ambiguous.md of the case, not issue.md")
    parser.add_argument("--steps", type=int, default=200)
    parser.add_argument("--tokens", type=int, default=20_000_000)
    parser.add_argument("--duration", default="45m")
    parser.add_argument("--ref", help="run the agent of this commit")
    parser.add_argument("--keep-image", action="store_true", help="do not build the image again")
    parser.add_argument("--rejudge", type=pathlib.Path, metavar="DIR", help="judge the work of an earlier run again")
    args = parser.parse_args()
    if args.rejudge:
        for name in args.cases:
            own = args.rejudge / name
            verdict = judge(load(name), (own / "work.patch").read_bytes(), own / "judge-again.txt")
            result = {**json.loads((own / "result.json").read_text()), "verdict": verdict}
            (own / "result.json").write_text(json.dumps(result, indent=2, ensure_ascii=False) + "\n")
            print(f"{name}: {verdict}", flush=True)
        return 0
    if not args.solution and not (args.cases and args.model and args.token_file):
        parser.error("name the cases, --model and --token-file, or use --solution")
    if args.ref and args.solution:
        parser.error("--solution runs no agent, so it has no --ref")
    cases = [load(name) for name in args.cases or sorted(p.name for p in CASES.iterdir())]
    if missing := [c["name"] for c in cases if not issue_file(c, args.ambiguous).exists()]:
        parser.error("no ambiguous.md: " + " ".join(missing))

    directory = ROOT / "tmp" / "orchestrator-eval" / time.strftime("%Y%m%d-%H%M%S")
    directory.mkdir(parents=True)
    (directory / "run.json").write_text(json.dumps(conditions(args, cases), indent=2) + "\n")
    if not args.keep_image:
        build_image(cases[0]["base"])
    if not args.solution:
        args.program = str(directory / "agent-eval")
        build_program(args.ref, args.program)

    # An ambiguous issue is there to be asked about.
    wanted, good = "asked" if args.ambiguous else "solved", 0
    for case in cases:
        own = directory / case["name"]
        own.mkdir()
        try:
            patch, result = (solution(case), {}) if args.solution else work(case, args, own)
        except (RuntimeError, subprocess.CalledProcessError) as error:
            # The container or the program broke: this says nothing about the agent.
            print(json.dumps({"case": case["name"], "verdict": "not judged", "error": str(error)}), flush=True)
            continue
        if engine_failed(result):
            print(json.dumps({"case": case["name"], "verdict": "not judged", **result}, ensure_ascii=False), flush=True)
            print("stopped: the next cases would fail in the same way", flush=True)
            break
        (own / "work.patch").write_bytes(patch)
        # Judged also when the agent gave up: work that is right but was cut off is worth knowing.
        issue = hashlib.sha256(issue_file(case, args.ambiguous).read_bytes()).hexdigest()
        result = {"case": case["name"], "model": args.model, "issue": issue, **result,
                  "verdict": verdict_of(result, lambda: judge(case, patch, own / "judge.txt"))}
        (own / "result.json").write_text(json.dumps(result, indent=2, ensure_ascii=False) + "\n")
        good += result["verdict"] == wanted
        print(json.dumps({k: v for k, v in result.items() if k != "summary"}, ensure_ascii=False), flush=True)
    print(f"{good} of {len(cases)} {wanted}; {directory}")
    return 0 if good == len(cases) else 1


if __name__ == "__main__":
    sys.exit(main())
