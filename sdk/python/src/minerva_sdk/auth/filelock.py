"""The lock on credentials.json (docs/design/sdk-common-behavior.md section 4).

Every SDK takes it the same way, so the protocol is the exclusive creation of a file: Node.js has no flock.
"""

from __future__ import annotations

import os
import threading
import time
import uuid
from collections.abc import Callable, Iterator
from contextlib import contextmanager, suppress
from pathlib import Path

from connectrpc.code import Code
from connectrpc.errors import ConnectError

LOCK_SUFFIX = ".lock"
#: A lock left untouched for this long is taken over. Its owner touches it five times as often.
LOCK_STALE = 10.0
#: Longer than one token request of any SDK.
LOCK_WAIT_TIMEOUT = 45.0
_POLL = 0.05


_WINDOWS_PATIENCE = 2.0


def retry_while_open[T](fn: Callable[[], T], *, windows: bool = os.name == "nt") -> T:
    """Run ``fn`` again for a moment when it fails on Windows, which refuses to replace or remove a file
    while another process has it open, if only to read it. Elsewhere ``fn`` runs once."""
    start = time.monotonic()
    while True:
        try:
            return fn()
        except FileNotFoundError:
            raise
        except OSError:
            if not windows or time.monotonic() - start > _WINDOWS_PATIENCE:
                raise
        time.sleep(0.005)


@contextmanager
def file_lock(
    path: Path,
    *,
    stale: float = LOCK_STALE,
    wait_timeout: float = LOCK_WAIT_TIMEOUT,
    cancelled: threading.Event | None = None,
) -> Iterator[None]:
    """Hold the lock file at ``path``, against other processes and SDKs too. Blocks: call it from a thread."""
    owner = uuid.uuid4().hex
    _acquire(path, owner, stale, wait_timeout, cancelled)
    done = threading.Event()
    heartbeat = threading.Thread(target=_touch, args=(path, stale / 5, done), daemon=True)
    heartbeat.start()
    try:
        yield
    finally:
        done.set()
        heartbeat.join()
        # Not ours any more if this process was suspended for so long that a waiter took it over.
        state = _read(path)
        if state is not None and state[0] == owner:
            with suppress(OSError):
                retry_while_open(lambda: path.unlink(missing_ok=True))


def _acquire(
    path: Path, owner: str, stale: float, wait_timeout: float, cancelled: threading.Event | None
) -> None:
    # Measured on this process's own clock: the file's mtime may come from another machine, or predate
    # a suspend that also stopped the owner.
    deadline = time.monotonic() + wait_timeout
    seen: tuple[str, int] | None = None
    seen_at = 0.0
    while not _create(path, owner):
        state = _read(path)
        if state is not None:
            if state != seen:
                seen, seen_at = state, time.monotonic()
            elif time.monotonic() - seen_at >= stale:
                _break_stale(path, state[0], owner)
                seen = None
                continue
        if time.monotonic() >= deadline or (cancelled is not None and cancelled.is_set()):
            raise ConnectError(
                Code.UNAVAILABLE, f"timed out waiting for the lock {path} held by another process"
            )
        time.sleep(_POLL)


def _create(path: Path, owner: str) -> bool:
    try:
        fd = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    except FileExistsError:
        return False
    except PermissionError:
        if os.name == "nt":  # Windows denies access to the name of a file that is being removed
            return False
        raise
    with os.fdopen(fd, "w") as f:
        f.write(owner)
    return True


def _read(path: Path) -> tuple[str, int] | None:
    """The owner and the mtime: a lock that a live owner holds changes its mtime."""
    try:
        touched = path.stat().st_mtime_ns
        return path.read_text(), touched
    except OSError:
        return None


def _touch(path: Path, interval: float, done: threading.Event) -> None:
    while not done.wait(interval):
        with suppress(OSError):
            os.utime(path)


def _break_stale(path: Path, stale_owner: str, own: str) -> None:
    """Remove the lock of ``stale_owner``.

    Another waiter may have done so already and hold a new lock at the same path, so the file is moved
    aside, looked at, and put back if it is not the stale one.
    """
    aside = path.with_name(f"{path.name}.{own}")
    try:
        retry_while_open(lambda: path.rename(aside))
    except OSError:
        return
    moved = _read(aside)
    if moved is not None and moved[0] != stale_owner:
        with suppress(OSError):  # fails, rightly, if someone holds the lock by now
            os.link(aside, path)
    with suppress(OSError):
        retry_while_open(lambda: aside.unlink(missing_ok=True))
