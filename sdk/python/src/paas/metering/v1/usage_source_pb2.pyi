import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class MeterKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    METER_KIND_UNSPECIFIED: _ClassVar[MeterKind]
    METER_KIND_SNAPSHOT: _ClassVar[MeterKind]
    METER_KIND_INTERVAL: _ClassVar[MeterKind]
METER_KIND_UNSPECIFIED: MeterKind
METER_KIND_SNAPSHOT: MeterKind
METER_KIND_INTERVAL: MeterKind

class SupportedMeter(_message.Message):
    __slots__ = ("meter", "kind")
    METER_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    meter: str
    kind: MeterKind
    def __init__(self, meter: _Optional[str] = ..., kind: _Optional[_Union[MeterKind, str]] = ...) -> None: ...

class ListSupportedMetersRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListSupportedMetersResponse(_message.Message):
    __slots__ = ("meters",)
    METERS_FIELD_NUMBER: _ClassVar[int]
    meters: _containers.RepeatedCompositeFieldContainer[SupportedMeter]
    def __init__(self, meters: _Optional[_Iterable[_Union[SupportedMeter, _Mapping]]] = ...) -> None: ...

class GetSnapshotRequest(_message.Message):
    __slots__ = ("meters", "page_size", "page_token")
    METERS_FIELD_NUMBER: _ClassVar[int]
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    meters: _containers.RepeatedScalarFieldContainer[str]
    page_size: int
    page_token: str
    def __init__(self, meters: _Optional[_Iterable[str]] = ..., page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class SnapshotValue(_message.Message):
    __slots__ = ("project_id", "meter", "value", "unit")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    METER_FIELD_NUMBER: _ClassVar[int]
    VALUE_FIELD_NUMBER: _ClassVar[int]
    UNIT_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    meter: str
    value: float
    unit: str
    def __init__(self, project_id: _Optional[str] = ..., meter: _Optional[str] = ..., value: _Optional[float] = ..., unit: _Optional[str] = ...) -> None: ...

class GetSnapshotResponse(_message.Message):
    __slots__ = ("values", "measure_time", "next_page_token")
    VALUES_FIELD_NUMBER: _ClassVar[int]
    MEASURE_TIME_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    values: _containers.RepeatedCompositeFieldContainer[SnapshotValue]
    measure_time: _timestamp_pb2.Timestamp
    next_page_token: str
    def __init__(self, values: _Optional[_Iterable[_Union[SnapshotValue, _Mapping]]] = ..., measure_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class GetIntervalUsageRequest(_message.Message):
    __slots__ = ("meters", "start_time", "end_time", "page_size", "page_token")
    METERS_FIELD_NUMBER: _ClassVar[int]
    START_TIME_FIELD_NUMBER: _ClassVar[int]
    END_TIME_FIELD_NUMBER: _ClassVar[int]
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    meters: _containers.RepeatedScalarFieldContainer[str]
    start_time: _timestamp_pb2.Timestamp
    end_time: _timestamp_pb2.Timestamp
    page_size: int
    page_token: str
    def __init__(self, meters: _Optional[_Iterable[str]] = ..., start_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., end_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class IntervalValue(_message.Message):
    __slots__ = ("project_id", "cluster_id", "service", "meter", "quantity", "unit")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    SERVICE_FIELD_NUMBER: _ClassVar[int]
    METER_FIELD_NUMBER: _ClassVar[int]
    QUANTITY_FIELD_NUMBER: _ClassVar[int]
    UNIT_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    cluster_id: str
    service: str
    meter: str
    quantity: float
    unit: str
    def __init__(self, project_id: _Optional[str] = ..., cluster_id: _Optional[str] = ..., service: _Optional[str] = ..., meter: _Optional[str] = ..., quantity: _Optional[float] = ..., unit: _Optional[str] = ...) -> None: ...

class PartialFailure(_message.Message):
    __slots__ = ("cluster_id", "reason")
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    cluster_id: str
    reason: str
    def __init__(self, cluster_id: _Optional[str] = ..., reason: _Optional[str] = ...) -> None: ...

class ClusterRetention(_message.Message):
    __slots__ = ("cluster_id", "retention_seconds")
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    RETENTION_SECONDS_FIELD_NUMBER: _ClassVar[int]
    cluster_id: str
    retention_seconds: int
    def __init__(self, cluster_id: _Optional[str] = ..., retention_seconds: _Optional[int] = ...) -> None: ...

class GetIntervalUsageResponse(_message.Message):
    __slots__ = ("values", "partial_failures", "next_page_token", "cluster_retentions")
    VALUES_FIELD_NUMBER: _ClassVar[int]
    PARTIAL_FAILURES_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    CLUSTER_RETENTIONS_FIELD_NUMBER: _ClassVar[int]
    values: _containers.RepeatedCompositeFieldContainer[IntervalValue]
    partial_failures: _containers.RepeatedCompositeFieldContainer[PartialFailure]
    next_page_token: str
    cluster_retentions: _containers.RepeatedCompositeFieldContainer[ClusterRetention]
    def __init__(self, values: _Optional[_Iterable[_Union[IntervalValue, _Mapping]]] = ..., partial_failures: _Optional[_Iterable[_Union[PartialFailure, _Mapping]]] = ..., next_page_token: _Optional[str] = ..., cluster_retentions: _Optional[_Iterable[_Union[ClusterRetention, _Mapping]]] = ...) -> None: ...
