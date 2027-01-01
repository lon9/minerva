import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class WorkloadKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    WORKLOAD_KIND_UNSPECIFIED: _ClassVar[WorkloadKind]
    WORKLOAD_KIND_APPLICATION: _ClassVar[WorkloadKind]
    WORKLOAD_KIND_FUNCTION: _ClassVar[WorkloadKind]
    WORKLOAD_KIND_JOB: _ClassVar[WorkloadKind]

class WorkloadMetric(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    WORKLOAD_METRIC_UNSPECIFIED: _ClassVar[WorkloadMetric]
    WORKLOAD_METRIC_REQUEST_RATE: _ClassVar[WorkloadMetric]
    WORKLOAD_METRIC_ERROR_RATE: _ClassVar[WorkloadMetric]
    WORKLOAD_METRIC_LATENCY_P50: _ClassVar[WorkloadMetric]
    WORKLOAD_METRIC_LATENCY_P95: _ClassVar[WorkloadMetric]
    WORKLOAD_METRIC_LATENCY_P99: _ClassVar[WorkloadMetric]
    WORKLOAD_METRIC_CPU_USAGE: _ClassVar[WorkloadMetric]
    WORKLOAD_METRIC_MEMORY_USAGE: _ClassVar[WorkloadMetric]
    WORKLOAD_METRIC_READY_REPLICAS: _ClassVar[WorkloadMetric]

class LogLevel(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    LOG_LEVEL_UNSPECIFIED: _ClassVar[LogLevel]
    LOG_LEVEL_INFO: _ClassVar[LogLevel]
    LOG_LEVEL_WARN: _ClassVar[LogLevel]
    LOG_LEVEL_ERROR: _ClassVar[LogLevel]
WORKLOAD_KIND_UNSPECIFIED: WorkloadKind
WORKLOAD_KIND_APPLICATION: WorkloadKind
WORKLOAD_KIND_FUNCTION: WorkloadKind
WORKLOAD_KIND_JOB: WorkloadKind
WORKLOAD_METRIC_UNSPECIFIED: WorkloadMetric
WORKLOAD_METRIC_REQUEST_RATE: WorkloadMetric
WORKLOAD_METRIC_ERROR_RATE: WorkloadMetric
WORKLOAD_METRIC_LATENCY_P50: WorkloadMetric
WORKLOAD_METRIC_LATENCY_P95: WorkloadMetric
WORKLOAD_METRIC_LATENCY_P99: WorkloadMetric
WORKLOAD_METRIC_CPU_USAGE: WorkloadMetric
WORKLOAD_METRIC_MEMORY_USAGE: WorkloadMetric
WORKLOAD_METRIC_READY_REPLICAS: WorkloadMetric
LOG_LEVEL_UNSPECIFIED: LogLevel
LOG_LEVEL_INFO: LogLevel
LOG_LEVEL_WARN: LogLevel
LOG_LEVEL_ERROR: LogLevel

class GetWorkloadLogsRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "workload_kind", "workload_id", "start_time", "end_time", "limit", "pod", "container", "contains", "follow", "min_level")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    WORKLOAD_KIND_FIELD_NUMBER: _ClassVar[int]
    WORKLOAD_ID_FIELD_NUMBER: _ClassVar[int]
    START_TIME_FIELD_NUMBER: _ClassVar[int]
    END_TIME_FIELD_NUMBER: _ClassVar[int]
    LIMIT_FIELD_NUMBER: _ClassVar[int]
    POD_FIELD_NUMBER: _ClassVar[int]
    CONTAINER_FIELD_NUMBER: _ClassVar[int]
    CONTAINS_FIELD_NUMBER: _ClassVar[int]
    FOLLOW_FIELD_NUMBER: _ClassVar[int]
    MIN_LEVEL_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    workload_kind: WorkloadKind
    workload_id: str
    start_time: _timestamp_pb2.Timestamp
    end_time: _timestamp_pb2.Timestamp
    limit: int
    pod: str
    container: str
    contains: str
    follow: bool
    min_level: LogLevel
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., workload_kind: _Optional[_Union[WorkloadKind, str]] = ..., workload_id: _Optional[str] = ..., start_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., end_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., limit: _Optional[int] = ..., pod: _Optional[str] = ..., container: _Optional[str] = ..., contains: _Optional[str] = ..., follow: _Optional[bool] = ..., min_level: _Optional[_Union[LogLevel, str]] = ...) -> None: ...

class QueryWorkloadLogsRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "workload_kind", "workload_id", "start_time", "end_time", "limit", "pod", "container", "contains", "min_level")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    WORKLOAD_KIND_FIELD_NUMBER: _ClassVar[int]
    WORKLOAD_ID_FIELD_NUMBER: _ClassVar[int]
    START_TIME_FIELD_NUMBER: _ClassVar[int]
    END_TIME_FIELD_NUMBER: _ClassVar[int]
    LIMIT_FIELD_NUMBER: _ClassVar[int]
    POD_FIELD_NUMBER: _ClassVar[int]
    CONTAINER_FIELD_NUMBER: _ClassVar[int]
    CONTAINS_FIELD_NUMBER: _ClassVar[int]
    MIN_LEVEL_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    workload_kind: WorkloadKind
    workload_id: str
    start_time: _timestamp_pb2.Timestamp
    end_time: _timestamp_pb2.Timestamp
    limit: int
    pod: str
    container: str
    contains: str
    min_level: LogLevel
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., workload_kind: _Optional[_Union[WorkloadKind, str]] = ..., workload_id: _Optional[str] = ..., start_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., end_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., limit: _Optional[int] = ..., pod: _Optional[str] = ..., container: _Optional[str] = ..., contains: _Optional[str] = ..., min_level: _Optional[_Union[LogLevel, str]] = ...) -> None: ...

class QueryWorkloadLogsResponse(_message.Message):
    __slots__ = ("entries",)
    ENTRIES_FIELD_NUMBER: _ClassVar[int]
    entries: _containers.RepeatedCompositeFieldContainer[LogEntry]
    def __init__(self, entries: _Optional[_Iterable[_Union[LogEntry, _Mapping]]] = ...) -> None: ...

class LogEntry(_message.Message):
    __slots__ = ("time", "pod", "container", "message")
    TIME_FIELD_NUMBER: _ClassVar[int]
    POD_FIELD_NUMBER: _ClassVar[int]
    CONTAINER_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    time: _timestamp_pb2.Timestamp
    pod: str
    container: str
    message: str
    def __init__(self, time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., pod: _Optional[str] = ..., container: _Optional[str] = ..., message: _Optional[str] = ...) -> None: ...

class GetWorkloadMetricsRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "workload_kind", "workload_id", "metric", "start_time", "end_time", "step_seconds")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    WORKLOAD_KIND_FIELD_NUMBER: _ClassVar[int]
    WORKLOAD_ID_FIELD_NUMBER: _ClassVar[int]
    METRIC_FIELD_NUMBER: _ClassVar[int]
    START_TIME_FIELD_NUMBER: _ClassVar[int]
    END_TIME_FIELD_NUMBER: _ClassVar[int]
    STEP_SECONDS_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    workload_kind: WorkloadKind
    workload_id: str
    metric: WorkloadMetric
    start_time: _timestamp_pb2.Timestamp
    end_time: _timestamp_pb2.Timestamp
    step_seconds: int
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., workload_kind: _Optional[_Union[WorkloadKind, str]] = ..., workload_id: _Optional[str] = ..., metric: _Optional[_Union[WorkloadMetric, str]] = ..., start_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., end_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., step_seconds: _Optional[int] = ...) -> None: ...

class GetWorkloadMetricsResponse(_message.Message):
    __slots__ = ("points",)
    POINTS_FIELD_NUMBER: _ClassVar[int]
    points: _containers.RepeatedCompositeFieldContainer[MetricPoint]
    def __init__(self, points: _Optional[_Iterable[_Union[MetricPoint, _Mapping]]] = ...) -> None: ...

class MetricPoint(_message.Message):
    __slots__ = ("time", "value")
    TIME_FIELD_NUMBER: _ClassVar[int]
    VALUE_FIELD_NUMBER: _ClassVar[int]
    time: _timestamp_pb2.Timestamp
    value: float
    def __init__(self, time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., value: _Optional[float] = ...) -> None: ...
