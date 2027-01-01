import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from minerva_paas.gen.paas.metering.v1 import metering_pb2 as _metering_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class GetOrganizationUsageRequest(_message.Message):
    __slots__ = ("organization_id", "start_time", "end_time", "meters")
    ORGANIZATION_ID_FIELD_NUMBER: _ClassVar[int]
    START_TIME_FIELD_NUMBER: _ClassVar[int]
    END_TIME_FIELD_NUMBER: _ClassVar[int]
    METERS_FIELD_NUMBER: _ClassVar[int]
    organization_id: str
    start_time: _timestamp_pb2.Timestamp
    end_time: _timestamp_pb2.Timestamp
    meters: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, organization_id: _Optional[str] = ..., start_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., end_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., meters: _Optional[_Iterable[str]] = ...) -> None: ...

class MeterTotal(_message.Message):
    __slots__ = ("meter", "unit", "quantity", "incomplete_hours")
    METER_FIELD_NUMBER: _ClassVar[int]
    UNIT_FIELD_NUMBER: _ClassVar[int]
    QUANTITY_FIELD_NUMBER: _ClassVar[int]
    INCOMPLETE_HOURS_FIELD_NUMBER: _ClassVar[int]
    meter: str
    unit: str
    quantity: str
    incomplete_hours: int
    def __init__(self, meter: _Optional[str] = ..., unit: _Optional[str] = ..., quantity: _Optional[str] = ..., incomplete_hours: _Optional[int] = ...) -> None: ...

class ProjectUsage(_message.Message):
    __slots__ = ("project_id", "meters")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    METERS_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    meters: _containers.RepeatedCompositeFieldContainer[MeterTotal]
    def __init__(self, project_id: _Optional[str] = ..., meters: _Optional[_Iterable[_Union[MeterTotal, _Mapping]]] = ...) -> None: ...

class GetOrganizationUsageResponse(_message.Message):
    __slots__ = ("totals", "projects")
    TOTALS_FIELD_NUMBER: _ClassVar[int]
    PROJECTS_FIELD_NUMBER: _ClassVar[int]
    totals: _containers.RepeatedCompositeFieldContainer[MeterTotal]
    projects: _containers.RepeatedCompositeFieldContainer[ProjectUsage]
    def __init__(self, totals: _Optional[_Iterable[_Union[MeterTotal, _Mapping]]] = ..., projects: _Optional[_Iterable[_Union[ProjectUsage, _Mapping]]] = ...) -> None: ...

class ListUsageAcrossProjectsRequest(_message.Message):
    __slots__ = ("meter", "start_time", "end_time", "page_size", "page_token")
    METER_FIELD_NUMBER: _ClassVar[int]
    START_TIME_FIELD_NUMBER: _ClassVar[int]
    END_TIME_FIELD_NUMBER: _ClassVar[int]
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    meter: str
    start_time: _timestamp_pb2.Timestamp
    end_time: _timestamp_pb2.Timestamp
    page_size: int
    page_token: str
    def __init__(self, meter: _Optional[str] = ..., start_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., end_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class ProjectMeterUsage(_message.Message):
    __slots__ = ("project_id", "organization_id", "quantity", "incomplete_hours")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ORGANIZATION_ID_FIELD_NUMBER: _ClassVar[int]
    QUANTITY_FIELD_NUMBER: _ClassVar[int]
    INCOMPLETE_HOURS_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    organization_id: str
    quantity: str
    incomplete_hours: int
    def __init__(self, project_id: _Optional[str] = ..., organization_id: _Optional[str] = ..., quantity: _Optional[str] = ..., incomplete_hours: _Optional[int] = ...) -> None: ...

class ListUsageAcrossProjectsResponse(_message.Message):
    __slots__ = ("unit", "projects", "next_page_token")
    UNIT_FIELD_NUMBER: _ClassVar[int]
    PROJECTS_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    unit: str
    projects: _containers.RepeatedCompositeFieldContainer[ProjectMeterUsage]
    next_page_token: str
    def __init__(self, unit: _Optional[str] = ..., projects: _Optional[_Iterable[_Union[ProjectMeterUsage, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class ExportUsageRequest(_message.Message):
    __slots__ = ("start_time", "end_time", "granularity", "organization_id", "project_id", "reason")
    START_TIME_FIELD_NUMBER: _ClassVar[int]
    END_TIME_FIELD_NUMBER: _ClassVar[int]
    GRANULARITY_FIELD_NUMBER: _ClassVar[int]
    ORGANIZATION_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    start_time: _timestamp_pb2.Timestamp
    end_time: _timestamp_pb2.Timestamp
    granularity: _metering_pb2.Granularity
    organization_id: str
    project_id: str
    reason: str
    def __init__(self, start_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., end_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., granularity: _Optional[_Union[_metering_pb2.Granularity, str]] = ..., organization_id: _Optional[str] = ..., project_id: _Optional[str] = ..., reason: _Optional[str] = ...) -> None: ...

class UsageRecord(_message.Message):
    __slots__ = ("project_id", "cluster_id", "service", "meter", "period_start_time", "organization_id", "quantity", "unit", "complete", "incomplete_hours")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    SERVICE_FIELD_NUMBER: _ClassVar[int]
    METER_FIELD_NUMBER: _ClassVar[int]
    PERIOD_START_TIME_FIELD_NUMBER: _ClassVar[int]
    ORGANIZATION_ID_FIELD_NUMBER: _ClassVar[int]
    QUANTITY_FIELD_NUMBER: _ClassVar[int]
    UNIT_FIELD_NUMBER: _ClassVar[int]
    COMPLETE_FIELD_NUMBER: _ClassVar[int]
    INCOMPLETE_HOURS_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    cluster_id: str
    service: str
    meter: str
    period_start_time: _timestamp_pb2.Timestamp
    organization_id: str
    quantity: str
    unit: str
    complete: bool
    incomplete_hours: int
    def __init__(self, project_id: _Optional[str] = ..., cluster_id: _Optional[str] = ..., service: _Optional[str] = ..., meter: _Optional[str] = ..., period_start_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., organization_id: _Optional[str] = ..., quantity: _Optional[str] = ..., unit: _Optional[str] = ..., complete: _Optional[bool] = ..., incomplete_hours: _Optional[int] = ...) -> None: ...

class ExportUsageResponse(_message.Message):
    __slots__ = ("records",)
    RECORDS_FIELD_NUMBER: _ClassVar[int]
    records: _containers.RepeatedCompositeFieldContainer[UsageRecord]
    def __init__(self, records: _Optional[_Iterable[_Union[UsageRecord, _Mapping]]] = ...) -> None: ...

class GetCollectorStatusRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class CollectorSourceStatus(_message.Message):
    __slots__ = ("source", "last_ok_period_start_time", "lag_seconds", "failed_period_start_times", "last_error", "gap_periods")
    SOURCE_FIELD_NUMBER: _ClassVar[int]
    LAST_OK_PERIOD_START_TIME_FIELD_NUMBER: _ClassVar[int]
    LAG_SECONDS_FIELD_NUMBER: _ClassVar[int]
    FAILED_PERIOD_START_TIMES_FIELD_NUMBER: _ClassVar[int]
    LAST_ERROR_FIELD_NUMBER: _ClassVar[int]
    GAP_PERIODS_FIELD_NUMBER: _ClassVar[int]
    source: str
    last_ok_period_start_time: _timestamp_pb2.Timestamp
    lag_seconds: int
    failed_period_start_times: _containers.RepeatedCompositeFieldContainer[_timestamp_pb2.Timestamp]
    last_error: str
    gap_periods: int
    def __init__(self, source: _Optional[str] = ..., last_ok_period_start_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., lag_seconds: _Optional[int] = ..., failed_period_start_times: _Optional[_Iterable[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]]] = ..., last_error: _Optional[str] = ..., gap_periods: _Optional[int] = ...) -> None: ...

class GetCollectorStatusResponse(_message.Message):
    __slots__ = ("sources",)
    SOURCES_FIELD_NUMBER: _ClassVar[int]
    sources: _containers.RepeatedCompositeFieldContainer[CollectorSourceStatus]
    def __init__(self, sources: _Optional[_Iterable[_Union[CollectorSourceStatus, _Mapping]]] = ...) -> None: ...
