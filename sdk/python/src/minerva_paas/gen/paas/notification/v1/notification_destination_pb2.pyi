import datetime

from google.protobuf import field_mask_pb2 as _field_mask_pb2
from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.api.v1 import options_pb2 as _options_pb2
from minerva_paas.gen.paas.notification.v1 import notification_common_pb2 as _notification_common_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class DestinationChannel(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    DESTINATION_CHANNEL_UNSPECIFIED: _ClassVar[DestinationChannel]
    DESTINATION_CHANNEL_SLACK: _ClassVar[DestinationChannel]
    DESTINATION_CHANNEL_DISCORD: _ClassVar[DestinationChannel]

class DestinationScope(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    DESTINATION_SCOPE_UNSPECIFIED: _ClassVar[DestinationScope]
    DESTINATION_SCOPE_PLATFORM: _ClassVar[DestinationScope]
    DESTINATION_SCOPE_PROJECT: _ClassVar[DestinationScope]
DESTINATION_CHANNEL_UNSPECIFIED: DestinationChannel
DESTINATION_CHANNEL_SLACK: DestinationChannel
DESTINATION_CHANNEL_DISCORD: DestinationChannel
DESTINATION_SCOPE_UNSPECIFIED: DestinationScope
DESTINATION_SCOPE_PLATFORM: DestinationScope
DESTINATION_SCOPE_PROJECT: DestinationScope

class Destination(_message.Message):
    __slots__ = ("destination_id", "scope", "project_id", "channel", "name", "webhook_host", "webhook_fingerprint", "event_type_prefixes", "min_severity", "enabled", "disabled_reason", "created_by", "create_time", "update_time", "webhook_url", "etag")
    DESTINATION_ID_FIELD_NUMBER: _ClassVar[int]
    SCOPE_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    CHANNEL_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    WEBHOOK_HOST_FIELD_NUMBER: _ClassVar[int]
    WEBHOOK_FINGERPRINT_FIELD_NUMBER: _ClassVar[int]
    EVENT_TYPE_PREFIXES_FIELD_NUMBER: _ClassVar[int]
    MIN_SEVERITY_FIELD_NUMBER: _ClassVar[int]
    ENABLED_FIELD_NUMBER: _ClassVar[int]
    DISABLED_REASON_FIELD_NUMBER: _ClassVar[int]
    CREATED_BY_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    UPDATE_TIME_FIELD_NUMBER: _ClassVar[int]
    WEBHOOK_URL_FIELD_NUMBER: _ClassVar[int]
    ETAG_FIELD_NUMBER: _ClassVar[int]
    destination_id: str
    scope: DestinationScope
    project_id: str
    channel: DestinationChannel
    name: str
    webhook_host: str
    webhook_fingerprint: str
    event_type_prefixes: _containers.RepeatedScalarFieldContainer[str]
    min_severity: _notification_common_pb2.Severity
    enabled: bool
    disabled_reason: str
    created_by: str
    create_time: _timestamp_pb2.Timestamp
    update_time: _timestamp_pb2.Timestamp
    webhook_url: str
    etag: str
    def __init__(self, destination_id: _Optional[str] = ..., scope: _Optional[_Union[DestinationScope, str]] = ..., project_id: _Optional[str] = ..., channel: _Optional[_Union[DestinationChannel, str]] = ..., name: _Optional[str] = ..., webhook_host: _Optional[str] = ..., webhook_fingerprint: _Optional[str] = ..., event_type_prefixes: _Optional[_Iterable[str]] = ..., min_severity: _Optional[_Union[_notification_common_pb2.Severity, str]] = ..., enabled: _Optional[bool] = ..., disabled_reason: _Optional[str] = ..., created_by: _Optional[str] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., update_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., webhook_url: _Optional[str] = ..., etag: _Optional[str] = ...) -> None: ...

class CreateDestinationRequest(_message.Message):
    __slots__ = ("project_id", "channel", "name", "webhook_url", "event_type_prefixes", "min_severity")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    CHANNEL_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    WEBHOOK_URL_FIELD_NUMBER: _ClassVar[int]
    EVENT_TYPE_PREFIXES_FIELD_NUMBER: _ClassVar[int]
    MIN_SEVERITY_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    channel: DestinationChannel
    name: str
    webhook_url: str
    event_type_prefixes: _containers.RepeatedScalarFieldContainer[str]
    min_severity: _notification_common_pb2.Severity
    def __init__(self, project_id: _Optional[str] = ..., channel: _Optional[_Union[DestinationChannel, str]] = ..., name: _Optional[str] = ..., webhook_url: _Optional[str] = ..., event_type_prefixes: _Optional[_Iterable[str]] = ..., min_severity: _Optional[_Union[_notification_common_pb2.Severity, str]] = ...) -> None: ...

class CreateDestinationResponse(_message.Message):
    __slots__ = ("destination",)
    DESTINATION_FIELD_NUMBER: _ClassVar[int]
    destination: Destination
    def __init__(self, destination: _Optional[_Union[Destination, _Mapping]] = ...) -> None: ...

class ListDestinationsRequest(_message.Message):
    __slots__ = ("project_id",)
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    def __init__(self, project_id: _Optional[str] = ...) -> None: ...

class ListDestinationsResponse(_message.Message):
    __slots__ = ("destinations",)
    DESTINATIONS_FIELD_NUMBER: _ClassVar[int]
    destinations: _containers.RepeatedCompositeFieldContainer[Destination]
    def __init__(self, destinations: _Optional[_Iterable[_Union[Destination, _Mapping]]] = ...) -> None: ...

class GetDestinationRequest(_message.Message):
    __slots__ = ("project_id", "destination_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    DESTINATION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    destination_id: str
    def __init__(self, project_id: _Optional[str] = ..., destination_id: _Optional[str] = ...) -> None: ...

class GetDestinationResponse(_message.Message):
    __slots__ = ("destination",)
    DESTINATION_FIELD_NUMBER: _ClassVar[int]
    destination: Destination
    def __init__(self, destination: _Optional[_Union[Destination, _Mapping]] = ...) -> None: ...

class UpdateDestinationRequest(_message.Message):
    __slots__ = ("project_id", "destination_id", "resource", "update_mask")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    DESTINATION_ID_FIELD_NUMBER: _ClassVar[int]
    RESOURCE_FIELD_NUMBER: _ClassVar[int]
    UPDATE_MASK_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    destination_id: str
    resource: Destination
    update_mask: _field_mask_pb2.FieldMask
    def __init__(self, project_id: _Optional[str] = ..., destination_id: _Optional[str] = ..., resource: _Optional[_Union[Destination, _Mapping]] = ..., update_mask: _Optional[_Union[_field_mask_pb2.FieldMask, _Mapping]] = ...) -> None: ...

class UpdateDestinationResponse(_message.Message):
    __slots__ = ("destination",)
    DESTINATION_FIELD_NUMBER: _ClassVar[int]
    destination: Destination
    def __init__(self, destination: _Optional[_Union[Destination, _Mapping]] = ...) -> None: ...

class DeleteDestinationRequest(_message.Message):
    __slots__ = ("project_id", "destination_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    DESTINATION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    destination_id: str
    def __init__(self, project_id: _Optional[str] = ..., destination_id: _Optional[str] = ...) -> None: ...

class DeleteDestinationResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class TestDestinationRequest(_message.Message):
    __slots__ = ("project_id", "destination_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    DESTINATION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    destination_id: str
    def __init__(self, project_id: _Optional[str] = ..., destination_id: _Optional[str] = ...) -> None: ...

class TestDestinationResponse(_message.Message):
    __slots__ = ("http_status", "delivered", "error")
    HTTP_STATUS_FIELD_NUMBER: _ClassVar[int]
    DELIVERED_FIELD_NUMBER: _ClassVar[int]
    ERROR_FIELD_NUMBER: _ClassVar[int]
    http_status: int
    delivered: bool
    error: str
    def __init__(self, http_status: _Optional[int] = ..., delivered: _Optional[bool] = ..., error: _Optional[str] = ...) -> None: ...
