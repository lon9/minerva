import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.common.v1 import status_pb2 as _status_pb2
from minerva_paas.gen.paas.database.v1 import database_pb2 as _database_pb2
from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class ListDatabasesAcrossProjectsRequest(_message.Message):
    __slots__ = ("project_id", "page_size", "page_token")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    page_size: int
    page_token: str
    def __init__(self, project_id: _Optional[str] = ..., page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class DatabaseSummary(_message.Message):
    __slots__ = ("database_id", "project_id", "environment_id", "cluster_id", "display_name", "version", "plan", "storage_gb", "high_availability", "suspended", "phase", "create_time")
    DATABASE_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    DISPLAY_NAME_FIELD_NUMBER: _ClassVar[int]
    VERSION_FIELD_NUMBER: _ClassVar[int]
    PLAN_FIELD_NUMBER: _ClassVar[int]
    STORAGE_GB_FIELD_NUMBER: _ClassVar[int]
    HIGH_AVAILABILITY_FIELD_NUMBER: _ClassVar[int]
    SUSPENDED_FIELD_NUMBER: _ClassVar[int]
    PHASE_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    database_id: str
    project_id: str
    environment_id: str
    cluster_id: str
    display_name: str
    version: str
    plan: _database_pb2.DatabasePlan
    storage_gb: int
    high_availability: bool
    suspended: bool
    phase: _status_pb2.ResourcePhase
    create_time: _timestamp_pb2.Timestamp
    def __init__(self, database_id: _Optional[str] = ..., project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., cluster_id: _Optional[str] = ..., display_name: _Optional[str] = ..., version: _Optional[str] = ..., plan: _Optional[_Union[_database_pb2.DatabasePlan, str]] = ..., storage_gb: _Optional[int] = ..., high_availability: _Optional[bool] = ..., suspended: _Optional[bool] = ..., phase: _Optional[_Union[_status_pb2.ResourcePhase, str]] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class ListDatabasesAcrossProjectsResponse(_message.Message):
    __slots__ = ("databases", "next_page_token")
    DATABASES_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    databases: _containers.RepeatedCompositeFieldContainer[DatabaseSummary]
    next_page_token: str
    def __init__(self, databases: _Optional[_Iterable[_Union[DatabaseSummary, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class ForceStopDatabaseRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "database_id", "reason")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DATABASE_ID_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    database_id: str
    reason: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., database_id: _Optional[str] = ..., reason: _Optional[str] = ...) -> None: ...

class ForceStopDatabaseResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...
