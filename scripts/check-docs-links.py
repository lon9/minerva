#!/usr/bin/env python3
"""Detect drift between hand-written Markdown and the repository tree.

Run from anywhere: `python3 scripts/check-docs-links.py` (or `make docs-check`).
Read-only: no Go build, no network. Three checks over tracked *.md files:

  link   [text](relative/path.md#anchor) must point at an existing file, and the
         anchor must match a heading of the target (GitHub slug rules).
  path   `services/foo/bar.go`-style inline code that starts with a top-level repo
         directory must exist (globs and <placeholders> are skipped).
  index  every *.md directly under docs/{architecture,design,guides,spikes,todo}/ must be
         linked from docs/README.md, so a new document cannot be left out of the index.
  adr    every docs/adr/NNNN-*.md must have a row in docs/adr/README.md whose status and date
         match the file's own **Status** / **Date** lines. ADRs still `proposed` after
         PROPOSED_STALE_DAYS are listed (informational, never fails the gate).

Existing violations are recorded in scripts/docs-links-baseline.txt so the gate fails only on
NEW drift. Remove a line once its violation is fixed; `--update-baseline` rewrites the file
(use it only after fixing what you can). Entries are `<file>: <kind>: <target>` (no line numbers,
so unrelated edits do not invalidate them).
"""
import datetime
import os
import re
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
BASELINE = os.path.join(ROOT, "scripts", "docs-links-baseline.txt")
os.chdir(ROOT)

# Top-level directories whose inline-code mentions are treated as repo paths.
PATH_ROOTS = (
    "apis", "cli", "cli-operator", "cmd", "config", "db", "deploy", "docs", "e2e", "mk",
    "pkg", "proto", "scripts", "sdk", "services", "web",
)
# Generated or vendored Markdown is not hand-written; drift there is covered by `make docs`.
SKIP_PREFIXES = ("web/packages/docs-content/generated/", "node_modules/")
# Point-in-time records (decisions, reviews, spikes) legitimately name files that were later
# renamed or removed, so only their links are checked, not inline-code paths.
HISTORICAL_PREFIXES = ("docs/adr/", "docs/spikes/",
    "docs/design/multicluster-test-environment-design.md")  # Hetzner-era record

# A checked item (`- [x]`) in a todo document records what was done at the time; the files it names
# may have moved since, so only open items and prose are path-checked there.
DONE_ITEM_RE = re.compile(r"^\s*-\s+\[x\]", re.IGNORECASE)
DONE_ITEM_PREFIXES = ("docs/todo/",)
# Names that look like repo paths but are Kubernetes resources (`kubectl get services/proxy`,
# `deploy/<name>`) or placeholders.
NOT_PATHS = {"services/proxy", "deploy/metering-admin"}
PLACEHOLDER_RE = re.compile(r"v[A-Z]\.[A-Z]")

LINK_RE = re.compile(r"(?<!!)\[[^\]]*\]\(([^)\s]+)(?:\s+\"[^\"]*\")?\)")
CODE_RE = re.compile(r"`([^`\n]+)`")
FENCE_RE = re.compile(r"^\s*(```|~~~)")
PATH_RE = re.compile(r"^[A-Za-z0-9_.\-/]+$")
ANCHOR_ID_RE = re.compile(r"<a\s+(?:id|name)=\"([^\"]+)\"", re.IGNORECASE)
GO_SYMBOL_RE = re.compile(r"^(.*?)\.[A-Za-z_]\w*(\.[A-Za-z_]\w*)*$")
SCHEME_RE = re.compile(r"^[a-z][a-z0-9+.\-]*:")

# docs/README.md is the index of these directories (their direct *.md children only; ADRs and
# service-interactions have their own README).
INDEX_FILE = "docs/README.md"
INDEXED_DIRS = ("architecture", "design", "guides", "spikes", "todo")


def tracked_markdown():
    out = subprocess.run(
        ["git", "ls-files", "*.md"], capture_output=True, text=True, check=True
    ).stdout.split("\n")
    return [p for p in out if p and not p.startswith(SKIP_PREFIXES) and os.path.isfile(p)]


def slug(heading):
    s = re.sub(r"[`*_~]", "", heading.strip().lower())
    s = re.sub(r"[^\w\- ]", "", s, flags=re.UNICODE)
    return s.replace(" ", "-")


_anchor_cache = {}


def anchors(path):
    if path not in _anchor_cache:
        found, seen, in_fence = set(), {}, False
        with open(path, encoding="utf-8") as f:
            for line in f:
                if FENCE_RE.match(line):
                    in_fence = not in_fence
                    continue
                found.update(a.lower() for a in ANCHOR_ID_RE.findall(line))
                m = None if in_fence else re.match(r"^#{1,6}\s+(.*?)\s*#*\s*$", line)
                if m:
                    base = slug(m.group(1))
                    n = seen.get(base, 0)
                    seen[base] = n + 1
                    found.add(base if n == 0 else f"{base}-{n}")
        _anchor_cache[path] = found
    return _anchor_cache[path]


def prose_lines(path):
    """Yield text lines outside fenced code blocks."""
    in_fence = False
    with open(path, encoding="utf-8") as f:
        for line in f:
            if FENCE_RE.match(line):
                in_fence = not in_fence
                continue
            if not in_fence:
                yield line


def check_link(md, target):
    if SCHEME_RE.match(target) or target.startswith("//"):
        return None  # http:, mailto:, ...
    file_part, _, frag = target.partition("#")
    file_part = file_part.split("?")[0]
    if not file_part:
        dest = md
    elif file_part.startswith("/"):
        dest = os.path.normpath(file_part.lstrip("/"))
    else:
        dest = os.path.normpath(os.path.join(os.path.dirname(md), file_part))
    if not os.path.exists(dest):
        return f"{md}: link: {target}"
    if frag and dest.endswith(".md") and frag.lower() not in anchors(dest):
        return f"{md}: anchor: {target}"
    return None


def check_path(md, code):
    code = code.strip().rstrip(".,;:")
    if not PATH_RE.match(code) or "/" not in code:
        return None  # globs, <placeholders>, {a,b}, commands with spaces
    if code.split("/", 1)[0] not in PATH_ROOTS:
        return None
    code = code.rstrip("/")
    if code in NOT_PATHS or PLACEHOLDER_RE.search(code):
        return None
    if ".." in code or os.path.exists(code):
        return None  # "a/.../b" is an elision, not a path
    symbol = GO_SYMBOL_RE.match(code)  # pkg/authz.Dial -> package dir pkg/authz
    if symbol and os.path.exists(symbol.group(1)):
        return None
    return f"{md}: path: {code}"


def check_index(markdown):
    """Report docs under INDEXED_DIRS that docs/README.md does not link to."""
    if INDEX_FILE not in markdown:
        return []
    linked = set()
    for line in prose_lines(INDEX_FILE):
        for target in LINK_RE.findall(CODE_RE.sub("", line)):
            if SCHEME_RE.match(target) or target.startswith("//"):
                continue
            file_part = target.partition("#")[0]
            if file_part:
                linked.add(os.path.normpath(os.path.join(os.path.dirname(INDEX_FILE), file_part)))
    return [
        f"{INDEX_FILE}: index: {md[len('docs/'):]}"
        for md in markdown
        if os.path.dirname(md) in tuple(f"docs/{d}" for d in INDEXED_DIRS) and md not in linked
    ]


ADR_DIR = "docs/adr"
ADR_INDEX = f"{ADR_DIR}/README.md"
ADR_FILE_RE = re.compile(r"^(\d{4})-.+\.md$")
ADR_STATUS_RE = re.compile(r"^\*\*Status\*\*:\s*(.+)$", re.MULTILINE)
ADR_DATE_RE = re.compile(r"^\*\*Date\*\*:\s*(\d{4}-\d\d-\d\d)", re.MULTILINE)
PROPOSED_STALE_DAYS = 30


def adr_table():
    """number -> (file name, status word, date) from the rows of docs/adr/README.md."""
    rows = {}
    with open(ADR_INDEX, encoding="utf-8") as f:
        for line in f:
            cells = [c.strip() for c in line.split("|")]
            m = re.match(r"\[(\d{4})\]\(([^)]+)\)", cells[1]) if len(cells) >= 6 else None
            if m:
                # A title may itself contain "|", so status and date are counted from the end.
                rows[m.group(1)] = (m.group(2), re.split(r"[\s（(:]", cells[-3])[0], cells[-2][:10])
    return rows


def read_adrs(markdown):
    """number -> (path, status word, date) from each ADR file's own header."""
    adrs = {}
    for md in markdown:
        m = ADR_FILE_RE.match(os.path.basename(md))
        if os.path.dirname(md) != ADR_DIR or not m:
            continue
        with open(md, encoding="utf-8") as f:
            text = f.read()
        status, date = ADR_STATUS_RE.search(text), ADR_DATE_RE.search(text)
        adrs[m.group(1)] = (
            md,
            re.split(r"[\s（(:]", status.group(1).strip())[0] if status else "",
            date.group(1) if date else "",
        )
    return adrs


def check_adr(adrs):
    """Report ADRs missing from, or inconsistent with, the docs/adr/README.md table."""
    if not os.path.exists(ADR_INDEX):
        return []
    table, problems = adr_table(), []
    for number, (path, status, date) in sorted(adrs.items()):
        name = os.path.basename(path)
        if not status or not date:
            problems.append(f"{path}: adr: missing **Status** or **Date** line")
        elif number not in table:
            problems.append(f"{ADR_INDEX}: adr: {number} has no row in the table")
        else:
            row_name, row_status, row_date = table[number]
            if row_name != name:
                problems.append(f"{ADR_INDEX}: adr: {number} row links {row_name}, file is {name}")
            if row_status != status:
                problems.append(f"{ADR_INDEX}: adr: {number} status {row_status} != file {status}")
            if row_date != date:
                problems.append(f"{ADR_INDEX}: adr: {number} date {row_date} != file {date}")
    problems += [
        f"{ADR_INDEX}: adr: {number} row has no file" for number in table if number not in adrs
    ]
    return problems


def report_stale_proposed(adrs):
    """Print ADRs that have stayed `proposed` too long. Informational only."""
    today = datetime.date.today()
    stale = []
    for number, (path, status, date) in sorted(adrs.items()):
        if status == "proposed" and date:
            age = (today - datetime.date.fromisoformat(date)).days
            if age >= PROPOSED_STALE_DAYS:
                stale.append(f"  ADR-{number} ({age} days): {os.path.basename(path)}")
    if stale:
        print(f"note: {len(stale)} ADR(s) still proposed after {PROPOSED_STALE_DAYS}+ days"
              " (accept, supersede or reject):")
        print("\n".join(stale))


def check_file(md):
    problems = []
    for line in prose_lines(md):
        without_code = CODE_RE.sub("", line)  # links inside code spans are examples
        problems += [check_link(md, t) for t in LINK_RE.findall(without_code)]
        done_item = md.startswith(DONE_ITEM_PREFIXES) and DONE_ITEM_RE.match(line)
        if not md.startswith(HISTORICAL_PREFIXES) and not done_item:
            problems += [check_path(md, c) for c in CODE_RE.findall(line)]
    return [p for p in problems if p]


def read_baseline():
    if not os.path.exists(BASELINE):
        return set()
    with open(BASELINE, encoding="utf-8") as f:
        return {line.rstrip("\n") for line in f if line.strip()}


def main():
    markdown = tracked_markdown()
    adrs = read_adrs(markdown)
    found = sorted(
        {p for md in markdown for p in check_file(md)}
        | set(check_index(markdown))
        | set(check_adr(adrs))
    )
    if "--update-baseline" in sys.argv:
        with open(BASELINE, "w", encoding="utf-8") as f:
            f.write("".join(p + "\n" for p in found))
        print(f"baseline updated: {len(found)} entries")
        return 0
    known = read_baseline()
    new = [p for p in found if p not in known]
    stale = sorted(known - set(found))
    for p in new:
        print(f"NEW   {p}")
    for p in stale:
        print(f"STALE baseline entry (already fixed, remove it): {p}")
    if new or stale:
        print(f"\n{len(new)} new violation(s), {len(stale)} stale baseline entry(ies).")
        return 1
    print(f"docs links/paths OK ({len(known)} known violation(s) in baseline)")
    report_stale_proposed(adrs)
    return 0


if __name__ == "__main__":
    sys.exit(main())
