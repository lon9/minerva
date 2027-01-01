#!/usr/bin/env python3
"""Prints the cloud-config that boots the Phase 1c test VM from the worker snapshot: the files
and preK3sCommands of workers.yaml.tmpl, without the k3s join.

    python3 user_data.py ../autoscaling/workers.yaml.tmpl >user-data.yaml
"""

import sys

import yaml


def main(template):
    with open(template, encoding="utf-8") as f:
        documents = [d for d in yaml.safe_load_all(f) if d]
    spec = next(d for d in documents if d["kind"] == "KThreesConfigTemplate")["spec"]["template"]["spec"]
    # One script, so that cloud-init status reports any command that fails. CAPVULTR appends
    # `ufw disable` to what it boots.
    script = "\n".join(["set -eu", *spec["preK3sCommands"], "ufw disable"])
    config = {"write_files": spec["files"], "runcmd": [["sh", "-c", script]]}
    sys.stdout.write("#cloud-config\n" + yaml.safe_dump(config, sort_keys=False))


if __name__ == "__main__":
    main(sys.argv[1])
