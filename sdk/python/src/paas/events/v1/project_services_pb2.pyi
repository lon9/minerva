import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class ProjectServicesChanged(_message.Message):
    __slots__ = ("project_id", "enabled_services", "services_version", "occur_time")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENABLED_SERVICES_FIELD_NUMBER: _ClassVar[int]
    SERVICES_VERSION_FIELD_NUMBER: _ClassVar[int]
    OCCUR_TIME_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    enabled_services: _containers.RepeatedScalarFieldContainer[str]
    services_version: int
    occur_time: _timestamp_pb2.Timestamp
    def __init__(self, project_id: _Optional[str] = ..., enabled_services: _Optional[_Iterable[str]] = ..., services_version: _Optional[int] = ..., occur_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...
