"""Endpoint option parsing (docs/design/sdk-common-behavior.md section 6)."""

from __future__ import annotations

from dataclasses import dataclass
from urllib.parse import urlsplit

_HTTPS_PORT = 443


@dataclass(frozen=True)
class ParsedEndpoint:
    base_url: str
    tls: bool


def parse_endpoint(endpoint: str) -> ParsedEndpoint:
    """`https://host[:port]` is TLS (port 443 by default; no path, query, fragment or userinfo);
    `http://host:port` and `host:port` are plaintext."""
    if endpoint == "":
        raise ValueError("endpoint is required")
    if endpoint.startswith("http://"):
        return ParsedEndpoint(endpoint.rstrip("/"), tls=False)
    if not endpoint.startswith("https://"):
        return ParsedEndpoint(f"http://{endpoint}", tls=False)
    bad = ValueError(f"endpoint {endpoint!r} must be https://host[:port]")
    try:
        u = urlsplit(endpoint)
        port = u.port
    except ValueError as e:
        raise bad from e
    if (
        not u.hostname
        or u.username is not None
        or u.password is not None
        or u.path.strip("/") != ""
        or u.query != ""
        or u.fragment != ""
        or endpoint.endswith("?")
        or endpoint.endswith("#")
    ):
        raise bad
    return ParsedEndpoint(f"https://{u.hostname}:{port or _HTTPS_PORT}", tls=True)
