"""credentials.json shared with the Go SDK and CLI (docs/design/sdk-common-behavior.md section 4)."""

from __future__ import annotations

import json
import os
import tempfile
import threading
from collections.abc import Iterator, Mapping
from contextlib import contextmanager
from dataclasses import dataclass
from pathlib import Path
from typing import Any

from connectrpc.code import Code
from connectrpc.errors import ConnectError

from .filelock import LOCK_SUFFIX, file_lock, retry_while_open

_ZERO_EXPIRY = "0001-01-01T00:00:00Z"


@dataclass(frozen=True)
class Credentials:
    """One profile's saved credentials; User and ServiceAccount fields are exclusive."""

    refresh_token: str | None = None
    access_token: str | None = None
    #: ISO 8601; None means unknown (treated as expired).
    expiry: str | None = None
    service_account_client_id: str | None = None
    service_account_client_secret: str | None = None


def default_credentials_path(env: Mapping[str, str] | None = None) -> Path:
    """``$XDG_CONFIG_HOME/minerva/credentials.json``, else ``~/.config/minerva/credentials.json``."""
    env = os.environ if env is None else env
    base = Path(env["XDG_CONFIG_HOME"]) if env.get("XDG_CONFIG_HOME") else Path.home() / ".config"
    return base / "minerva" / "credentials.json"


class Store:
    """Reads reject files readable by group or others (not checked on Windows)."""

    def __init__(self, path: Path | str | None = None) -> None:
        self.path = Path(path) if path is not None else default_credentials_path()

    def load(self, profile: str) -> Credentials:
        entry = self._read_all().get(profile)
        if not isinstance(entry, dict):
            raise ConnectError(Code.UNAUTHENTICATED, f'no saved credentials for profile "{profile}"')
        return _from_wire(entry)

    def save(self, profile: str, creds: Credentials) -> None:
        with self.locked():
            self.save_locked(profile, creds)

    @contextmanager
    def locked(self, cancelled: threading.Event | None = None) -> Iterator[None]:
        """Keep other processes, of any minerva SDK or CLI, from changing the file. Blocks."""
        self.path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        with file_lock(self.path.with_name(self.path.name + LOCK_SUFFIX), cancelled=cancelled):
            yield

    def save_locked(self, profile: str, creds: Credentials) -> None:
        """:meth:`save` for a caller inside :meth:`locked`."""
        try:
            all_ = self._read_all()
        except FileNotFoundError:
            all_ = {}
        all_[profile] = _to_wire(creds)
        self._write_all(all_)

    def delete(self, profile: str) -> None:
        with self.locked():
            all_ = self._read_all()
            all_.pop(profile, None)
            self._write_all(all_)

    def _read_all(self) -> dict[str, Any]:
        mode = self.path.stat().st_mode
        if os.name != "nt" and mode & 0o077:
            raise ConnectError(
                Code.UNAUTHENTICATED,
                f"credentials file {self.path} has mode {mode & 0o777:o}; "
                "it must not be accessible by group or others (chmod 600)",
            )
        try:
            parsed = json.loads(retry_while_open(self.path.read_text))
        except ValueError as e:
            raise ConnectError(Code.UNAUTHENTICATED, f"parse credentials file {self.path}: {e}") from e
        if not isinstance(parsed, dict):
            raise ConnectError(Code.UNAUTHENTICATED, f"parse credentials file {self.path}: not an object")
        return parsed

    def _write_all(self, all_: dict[str, Any]) -> None:
        fd, tmp = tempfile.mkstemp(dir=self.path.parent, prefix=f"{self.path.name}.", suffix=".tmp")
        try:
            with os.fdopen(fd, "w") as f:
                f.write(json.dumps(all_, indent=2) + "\n")
            os.chmod(tmp, 0o600)
            retry_while_open(lambda: os.replace(tmp, self.path))
        except BaseException:
            Path(tmp).unlink(missing_ok=True)
            raise


def _from_wire(w: dict[str, Any]) -> Credentials:
    expiry = w.get("expiry")
    return Credentials(
        refresh_token=w.get("refresh_token") or None,
        access_token=w.get("access_token") or None,
        expiry=expiry if expiry and expiry != _ZERO_EXPIRY else None,
        service_account_client_id=w.get("service_account_client_id") or None,
        service_account_client_secret=w.get("service_account_client_secret") or None,
    )


def _to_wire(c: Credentials) -> dict[str, str]:
    w: dict[str, str] = {}
    if c.refresh_token:
        w["refresh_token"] = c.refresh_token
    if c.access_token:
        w["access_token"] = c.access_token
    w["expiry"] = c.expiry or _ZERO_EXPIRY
    if c.service_account_client_id:
        w["service_account_client_id"] = c.service_account_client_id
    if c.service_account_client_secret:
        w["service_account_client_secret"] = c.service_account_client_secret
    return w
