#!/usr/bin/env python3
"""Measures the idle memory and CPU of the control plane running in a Kubernetes cluster.

Reads the kubelet summary API (/stats/summary) of every node through the API server, so it needs
neither metrics-server nor a port-forward, only a kubeconfig. Memory is the Pod working set; CPU is
the average over the sampling window, computed from the cumulative CPU time of each Pod.

Pods are grouped as:
  minerva services     containers built from cmd/<name> (names are read from cmd/), plus web-console
  kubernetes + cilium  kube-system and local-path-storage
  tenant workloads     namespaces starting with "env-" (excluded from the platform total)
  OSS dependencies     everything else (databases, NATS, Prometheus, Traefik, ...)

Usage:
  KUBECONFIG=~/.local/state/minerva/dev-cluster/kubeconfig \\
    python3 -I scripts/measure-footprint.py [--window 60] [--top 15] [--per-pod]

Results are documented in docs/architecture/footprint.md. Run it on an idle stack and record the environment
(nodes, host memory) next to the numbers.
"""

import argparse
import collections
import json
import pathlib
import subprocess
import time
from typing import NamedTuple

TENANT_NAMESPACE_PREFIX = "env-"
INFRA_NAMESPACES = ("kube-system", "local-path-storage")
EXTRA_OWN_SERVICES = ("web-console",)
NON_SERVICE_CMD_DIRS = ("internal",)
GROUP_ORDER = ("minerva services", "OSS dependencies", "kubernetes + cilium", "tenant workloads")
TENANT_GROUP = "tenant workloads"
MIB = 2**20


class Reading(NamedTuple):
    cpu_nanoseconds: int | None
    memory_bytes: int | None


class PodUsage(NamedTuple):
    group: str
    namespace: str
    name: str
    cores: float
    memory_bytes: int


def node_names() -> list[str]:
    raw = subprocess.check_output(["kubectl", "get", "nodes", "-o", "json"])
    return [node["metadata"]["name"] for node in json.loads(raw)["items"]]


def own_service_names(repo_root: pathlib.Path) -> tuple[str, ...]:
    cmd_dirs = (p.name for p in (repo_root / "cmd").iterdir() if p.is_dir())
    return tuple(n for n in cmd_dirs if n not in NON_SERVICE_CMD_DIRS) + EXTRA_OWN_SERVICES


def sample(nodes: list[str]) -> dict[tuple[str, str], Reading]:
    readings: dict[tuple[str, str], Reading] = {}
    for node in nodes:
        raw = subprocess.check_output(
            ["kubectl", "get", "--raw", f"/api/v1/nodes/{node}/proxy/stats/summary"]
        )
        for pod in json.loads(raw)["pods"]:
            ref = pod["podRef"]
            readings[(ref["namespace"], ref["name"])] = Reading(
                (pod.get("cpu") or {}).get("usageCoreNanoSeconds"),
                (pod.get("memory") or {}).get("workingSetBytes"),
            )
    return readings


def classify(namespace: str, name: str, own_services: tuple[str, ...]) -> str:
    if namespace.startswith(TENANT_NAMESPACE_PREFIX):
        return TENANT_GROUP
    if namespace in INFRA_NAMESPACES:
        return "kubernetes + cilium"
    if name.startswith(own_services):
        return "minerva services"
    return "OSS dependencies"


def measure(window: int, own_services: tuple[str, ...]) -> tuple[list[PodUsage], float]:
    nodes = node_names()
    before = sample(nodes)
    started = time.time()
    time.sleep(window)
    after = sample(nodes)
    elapsed = time.time() - started

    usages = []
    for (namespace, name), reading in after.items():
        earlier = before.get((namespace, name))
        if earlier is None or None in (earlier.cpu_nanoseconds, reading.cpu_nanoseconds, reading.memory_bytes):
            continue
        cores = (reading.cpu_nanoseconds - earlier.cpu_nanoseconds) / 1e9 / elapsed
        group = classify(namespace, name, own_services)
        usages.append(PodUsage(group, namespace, name, cores, reading.memory_bytes))
    return usages, elapsed


def print_report(usages: list[PodUsage], elapsed: float, top: int, per_pod: bool) -> None:
    pods = collections.Counter(u.group for u in usages)
    cores = collections.Counter()
    memory = collections.Counter()
    for usage in usages:
        cores[usage.group] += usage.cores
        memory[usage.group] += usage.memory_bytes

    print(f"window={elapsed:.0f}s pods={len(usages)}")
    print(f"{'group':<22}{'pods':>6}{'cpu_cores':>11}{'mem_MiB':>10}")
    for group in GROUP_ORDER:
        print(f"{group:<22}{pods[group]:>6}{cores[group]:>11.3f}{memory[group] / MIB:>10.0f}")
    platform = [g for g in GROUP_ORDER if g != TENANT_GROUP]
    print(
        f"{'platform (no tenant)':<22}{sum(pods[g] for g in platform):>6}"
        f"{sum(cores[g] for g in platform):>11.3f}{sum(memory[g] for g in platform) / MIB:>10.0f}"
    )

    own = [u for u in usages if u.group == "minerva services"]
    if own:
        largest = max(own, key=lambda u: u.memory_bytes)
        average = memory["minerva services"] / len(own) / MIB
        print(f"minerva services: average {average:.0f} MiB, largest {largest.memory_bytes / MIB:.0f} MiB ({largest.name})")

    print(f"--- top {top} pods by memory")
    for u in sorted(usages, key=lambda u: -u.memory_bytes)[:top]:
        print(f"{u.memory_bytes / MIB:>6.0f} MiB {u.cores:>7.3f} cores  {u.namespace}/{u.name}")

    if per_pod:
        print("--- all pods")
        for u in sorted(usages, key=lambda u: (GROUP_ORDER.index(u.group), -u.memory_bytes)):
            print(f"{u.group:<22}{u.memory_bytes / MIB:>6.0f} MiB {u.cores:>7.3f} cores  {u.namespace}/{u.name}")


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("--window", type=int, default=60, help="CPU sampling window in seconds")
    parser.add_argument("--top", type=int, default=15, help="number of largest pods to list")
    parser.add_argument("--per-pod", action="store_true", help="list every pod, grouped")
    args = parser.parse_args()

    repo_root = pathlib.Path(__file__).resolve().parent.parent
    usages, elapsed = measure(args.window, own_service_names(repo_root))
    print_report(usages, elapsed, args.top, args.per_pod)


if __name__ == "__main__":
    main()
