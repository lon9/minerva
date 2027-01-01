from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class ResourcePhase(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    RESOURCE_PHASE_UNSPECIFIED: _ClassVar[ResourcePhase]
    RESOURCE_PHASE_IN_PROGRESS: _ClassVar[ResourcePhase]
    RESOURCE_PHASE_AVAILABLE: _ClassVar[ResourcePhase]
    RESOURCE_PHASE_FAILED: _ClassVar[ResourcePhase]
    RESOURCE_PHASE_STOPPED: _ClassVar[ResourcePhase]
    RESOURCE_PHASE_DELETING: _ClassVar[ResourcePhase]
    RESOURCE_PHASE_DELETED: _ClassVar[ResourcePhase]
RESOURCE_PHASE_UNSPECIFIED: ResourcePhase
RESOURCE_PHASE_IN_PROGRESS: ResourcePhase
RESOURCE_PHASE_AVAILABLE: ResourcePhase
RESOURCE_PHASE_FAILED: ResourcePhase
RESOURCE_PHASE_STOPPED: ResourcePhase
RESOURCE_PHASE_DELETING: ResourcePhase
RESOURCE_PHASE_DELETED: ResourcePhase

class ResourceStatus(_message.Message):
    __slots__ = ("phase", "reason", "message")
    PHASE_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    phase: ResourcePhase
    reason: str
    message: str
    def __init__(self, phase: _Optional[_Union[ResourcePhase, str]] = ..., reason: _Optional[str] = ..., message: _Optional[str] = ...) -> None: ...
