"""Reads one profile from the CLI's config.yaml (flat ``key: value`` lines only; no YAML dependency)."""

import os
import re
from dataclasses import dataclass
from pathlib import Path


@dataclass(frozen=True)
class ProfileConfig:
    endpoint: str
    token_url: str
    client_id: str


def load_profile(name: str) -> ProfileConfig:
    path = Path(os.environ.get("MINERVA_CONFIG") or Path.home() / ".config" / "minerva" / "config.yaml")
    lines = path.read_text().split("\n")
    try:
        start = lines.index(f"    {name}:")
    except ValueError:
        raise RuntimeError(f"profile {name} not found in {path}") from None
    fields: dict[str, str] = {}
    for line in lines[start + 1 :]:
        m = re.match(r"^ {8}(\w+):\s*(.*)$", line)
        if not m:
            break
        fields[m[1]] = m[2].strip()
    return ProfileConfig(
        endpoint=fields.get("url") or f"http://{fields.get('endpoint')}",
        token_url=fields.get("token_url", ""),
        client_id=fields.get("client_id", "minerva-cli"),
    )
