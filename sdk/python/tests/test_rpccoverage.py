"""Cross-language drift guard: every RPC of every paas service is wrapped under minerva_paas/services,
unless sdk/testdata/rpc-coverage.json excludes it with a reason (mirrors sdk/go/rpc_coverage_test.go
and sdk/typescript/src/rpccoverage.test.ts)."""

from __future__ import annotations

import importlib
import json
import re
from pathlib import Path
from typing import Any

from google.protobuf.descriptor import ServiceDescriptor

import minerva_paas.services as services
from minerva_paas.gen import paas

TESTDATA = Path(__file__).resolve().parents[2] / "testdata"
FIXTURE: dict[str, dict[str, str]] = json.loads((TESTDATA / "rpc-coverage.json").read_text())


def all_services() -> list[ServiceDescriptor]:
    found: list[ServiceDescriptor] = []
    root = Path(next(iter(paas.__path__)))
    for path in sorted(root.rglob("*_pb2.py")):
        module = ".".join((paas.__name__, *path.relative_to(root).with_suffix("").parts))
        descriptor: Any = importlib.import_module(module).DESCRIPTOR
        found.extend(descriptor.services_by_name.values())
    return found


def snake(name: str) -> str:
    return re.sub(r"(?<!^)(?=[A-Z])", "_", name).lower()


def wrapper_source() -> str:
    root = Path(services.__file__).parent
    return "\n".join(p.read_text() for p in root.glob("*.py"))


def test_finds_the_generated_services() -> None:
    assert len(all_services()) > 30


def test_every_rpc_of_every_non_excluded_service_has_a_wrapper() -> None:
    # Arrange
    source = wrapper_source()

    # Act
    missing = [
        f"{svc.full_name}/{m.name}"
        for svc in all_services()
        if svc.full_name not in FIXTURE["excludedServices"]
        for m in svc.methods
        if f"{svc.full_name}/{m.name}" not in FIXTURE["excludedRpcs"]
        and not re.search(rf"\._\w+\.{snake(m.name)}\b", source)
    ]

    # Assert
    assert sorted(missing) == []


def test_exclusion_lists_name_only_services_and_rpcs_that_exist() -> None:
    # Arrange
    svcs = all_services()
    names = {s.full_name for s in svcs}
    rpcs = {f"{s.full_name}/{m.name}" for s in svcs for m in s.methods}

    # Act / Assert
    assert [n for n in FIXTURE["excludedServices"] if n not in names] == []
    assert [n for n in FIXTURE["excludedRpcs"] if n not in rpcs] == []
