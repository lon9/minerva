"""ResourceStatus helpers shared by the Wait* functions (mirrors sdk/go/status)."""

from __future__ import annotations

from typing import Protocol

from minerva_paas.gen.paas.common.v1.status_pb2 import ResourcePhase


class Status(Protocol):
    """A ``ResourceStatus`` or a service's own status message carrying the same ``phase``/``reason``."""

    @property
    def phase(self) -> int: ...
    @property
    def reason(self) -> str: ...


_SETTLED = frozenset(
    {
        ResourcePhase.RESOURCE_PHASE_AVAILABLE,
        ResourcePhase.RESOURCE_PHASE_FAILED,
        ResourcePhase.RESOURCE_PHASE_STOPPED,
        ResourcePhase.RESOURCE_PHASE_DELETED,
    }
)

# In-progress reasons that only the user's own change moves forward (sdk/go/status.blockedReasons).
_BLOCKED_REASONS = frozenset(
    {"NonRootRequired", "ImagePullFailed", "ReadinessProbeFailed", "OutOfMemory", "CrashLoop"}
)

# The same for a deletion: the user removes what refuses it, or an operator retries the cleanup.
_BLOCKED_DELETION_REASONS = frozenset({"DeletionBlocked", "AwaitingOperator"})


def is_settled(status: Status | None) -> bool:
    """True when the resource will not change on its own: Available, Failed, Stopped or Deleted."""
    return status is not None and status.phase in _SETTLED


def is_blocked(status: Status | None) -> bool:
    """True when the resource is still moving but only a person's action finishes it."""
    if status is None:
        return False
    if status.phase == ResourcePhase.RESOURCE_PHASE_DELETING:
        return status.reason in _BLOCKED_DELETION_REASONS
    return status.phase == ResourcePhase.RESOURCE_PHASE_IN_PROGRESS and status.reason in _BLOCKED_REASONS
