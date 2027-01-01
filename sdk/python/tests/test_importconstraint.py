"""ADR-0152 Decision 6: the SDK depends only on generated proto code, never on the server-side
pkg/ or services/ of this repository (mirrors sdk/go importconstraint_test.go)."""

import ast
import tomllib
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SRC = ROOT / "src"
FORBIDDEN_TOP = {"pkg", "services", "cmd", "db", "web"}


def imported_modules(path: Path) -> list[str]:
    names: list[str] = []
    for node in ast.walk(ast.parse(path.read_text())):
        if isinstance(node, ast.Import):
            names += [a.name for a in node.names]
        elif isinstance(node, ast.ImportFrom) and node.level == 0 and node.module:
            names.append(node.module)
    return names


def test_no_source_imports_repository_server_code() -> None:
    offenders = [
        str(p.relative_to(ROOT))
        for p in SRC.rglob("*.py")
        for m in imported_modules(p)
        if m.split(".")[0] in FORBIDDEN_TOP or m.startswith("github.com/")
    ]
    assert offenders == []


def test_hand_written_code_imports_only_generated_paas_packages_from_the_repo() -> None:
    # The only first-party top-level package besides minerva_sdk is the generated `paas`.
    first_party = {p.name for p in SRC.iterdir() if p.is_dir()}
    assert first_party == {"minerva_sdk", "paas"}


def test_pyproject_depends_on_no_path_or_workspace_dependency() -> None:
    pyproject = tomllib.loads((ROOT / "pyproject.toml").read_text())
    deps = pyproject["project"]["dependencies"] + [
        d for g in pyproject["dependency-groups"].values() for d in g
    ]
    assert [d for d in deps if "@" in d or "file:" in d or d.startswith("minerva")] == []
    assert (
        "tool" not in pyproject or "uv" not in pyproject["tool"] or "sources" not in pyproject["tool"]["uv"]
    )
