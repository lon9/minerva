from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from minerva_paas.gen.paas.notification.v1 import notification_destination_pb2 as _notification_destination_pb2
from minerva_paas.gen.paas.notification.v1 import notification_pb2 as _notification_pb2
from minerva_paas.gen.paas.notification.v1 import notification_common_pb2 as _notification_common_pb2
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class SendNotificationRequest(_message.Message):
    __slots__ = ("scope", "project_id", "principal_id", "message", "severity")
    SCOPE_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    PRINCIPAL_ID_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    SEVERITY_FIELD_NUMBER: _ClassVar[int]
    scope: _notification_common_pb2.Scope
    project_id: str
    principal_id: str
    message: str
    severity: _notification_common_pb2.Severity
    def __init__(self, scope: _Optional[_Union[_notification_common_pb2.Scope, str]] = ..., project_id: _Optional[str] = ..., principal_id: _Optional[str] = ..., message: _Optional[str] = ..., severity: _Optional[_Union[_notification_common_pb2.Severity, str]] = ...) -> None: ...

class SendNotificationResponse(_message.Message):
    __slots__ = ("notification_id",)
    NOTIFICATION_ID_FIELD_NUMBER: _ClassVar[int]
    notification_id: str
    def __init__(self, notification_id: _Optional[str] = ...) -> None: ...
