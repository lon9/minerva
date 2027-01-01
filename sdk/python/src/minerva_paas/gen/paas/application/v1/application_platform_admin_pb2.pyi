import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class ListOrphanedResourcesRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListOrphanedResourcesResponse(_message.Message):
    __slots__ = ("resources", "counts", "truncated", "check_time", "unreachable_cluster_ids")
    RESOURCES_FIELD_NUMBER: _ClassVar[int]
    COUNTS_FIELD_NUMBER: _ClassVar[int]
    TRUNCATED_FIELD_NUMBER: _ClassVar[int]
    CHECK_TIME_FIELD_NUMBER: _ClassVar[int]
    UNREACHABLE_CLUSTER_IDS_FIELD_NUMBER: _ClassVar[int]
    resources: _containers.RepeatedCompositeFieldContainer[OrphanedResource]
    counts: _containers.RepeatedCompositeFieldContainer[OrphanKindCount]
    truncated: bool
    check_time: _timestamp_pb2.Timestamp
    unreachable_cluster_ids: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, resources: _Optional[_Iterable[_Union[OrphanedResource, _Mapping]]] = ..., counts: _Optional[_Iterable[_Union[OrphanKindCount, _Mapping]]] = ..., truncated: _Optional[bool] = ..., check_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., unreachable_cluster_ids: _Optional[_Iterable[str]] = ...) -> None: ...

class OrphanKindCount(_message.Message):
    __slots__ = ("kind", "count")
    KIND_FIELD_NUMBER: _ClassVar[int]
    COUNT_FIELD_NUMBER: _ClassVar[int]
    kind: str
    count: int
    def __init__(self, kind: _Optional[str] = ..., count: _Optional[int] = ...) -> None: ...

class OrphanedResource(_message.Message):
    __slots__ = ("kind", "name", "namespace", "cluster_id", "project_id", "environment_id", "project_missing", "environment_missing", "create_time")
    KIND_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    NAMESPACE_FIELD_NUMBER: _ClassVar[int]
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_MISSING_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_MISSING_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    kind: str
    name: str
    namespace: str
    cluster_id: str
    project_id: str
    environment_id: str
    project_missing: bool
    environment_missing: bool
    create_time: _timestamp_pb2.Timestamp
    def __init__(self, kind: _Optional[str] = ..., name: _Optional[str] = ..., namespace: _Optional[str] = ..., cluster_id: _Optional[str] = ..., project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., project_missing: _Optional[bool] = ..., environment_missing: _Optional[bool] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...
