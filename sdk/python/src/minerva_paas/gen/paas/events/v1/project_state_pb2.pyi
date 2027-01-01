import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class ProjectLifecycleState(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PROJECT_LIFECYCLE_STATE_UNSPECIFIED: _ClassVar[ProjectLifecycleState]
    PROJECT_LIFECYCLE_STATE_ACTIVE: _ClassVar[ProjectLifecycleState]
    PROJECT_LIFECYCLE_STATE_DELETE_REQUESTED: _ClassVar[ProjectLifecycleState]
    PROJECT_LIFECYCLE_STATE_DELETING: _ClassVar[ProjectLifecycleState]
    PROJECT_LIFECYCLE_STATE_DELETED: _ClassVar[ProjectLifecycleState]
PROJECT_LIFECYCLE_STATE_UNSPECIFIED: ProjectLifecycleState
PROJECT_LIFECYCLE_STATE_ACTIVE: ProjectLifecycleState
PROJECT_LIFECYCLE_STATE_DELETE_REQUESTED: ProjectLifecycleState
PROJECT_LIFECYCLE_STATE_DELETING: ProjectLifecycleState
PROJECT_LIFECYCLE_STATE_DELETED: ProjectLifecycleState

class ProjectStateChanged(_message.Message):
    __slots__ = ("project_id", "state", "state_version", "occur_time")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    STATE_VERSION_FIELD_NUMBER: _ClassVar[int]
    OCCUR_TIME_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    state: ProjectLifecycleState
    state_version: int
    occur_time: _timestamp_pb2.Timestamp
    def __init__(self, project_id: _Optional[str] = ..., state: _Optional[_Union[ProjectLifecycleState, str]] = ..., state_version: _Optional[int] = ..., occur_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...
