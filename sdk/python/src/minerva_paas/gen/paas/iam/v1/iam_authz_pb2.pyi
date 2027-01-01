from minerva_paas.gen.paas.iam.v1 import common_pb2 as _common_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class DenyReason(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    DENY_REASON_UNSPECIFIED: _ClassVar[DenyReason]
    DENY_REASON_PERMISSION_DENIED: _ClassVar[DenyReason]
    DENY_REASON_SERVICE_NOT_ENABLED: _ClassVar[DenyReason]
DENY_REASON_UNSPECIFIED: DenyReason
DENY_REASON_PERMISSION_DENIED: DenyReason
DENY_REASON_SERVICE_NOT_ENABLED: DenyReason

class CheckPermissionRequest(_message.Message):
    __slots__ = ("project_id", "principal", "permission_key", "client_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    PRINCIPAL_FIELD_NUMBER: _ClassVar[int]
    PERMISSION_KEY_FIELD_NUMBER: _ClassVar[int]
    CLIENT_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    principal: _common_pb2.Principal
    permission_key: str
    client_id: str
    def __init__(self, project_id: _Optional[str] = ..., principal: _Optional[_Union[_common_pb2.Principal, _Mapping]] = ..., permission_key: _Optional[str] = ..., client_id: _Optional[str] = ...) -> None: ...

class CheckPermissionResponse(_message.Message):
    __slots__ = ("allowed", "deny_reason", "service_id")
    ALLOWED_FIELD_NUMBER: _ClassVar[int]
    DENY_REASON_FIELD_NUMBER: _ClassVar[int]
    SERVICE_ID_FIELD_NUMBER: _ClassVar[int]
    allowed: bool
    deny_reason: DenyReason
    service_id: str
    def __init__(self, allowed: _Optional[bool] = ..., deny_reason: _Optional[_Union[DenyReason, str]] = ..., service_id: _Optional[str] = ...) -> None: ...

class CheckPermissionsRequest(_message.Message):
    __slots__ = ("project_id", "principal", "permission_keys")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    PRINCIPAL_FIELD_NUMBER: _ClassVar[int]
    PERMISSION_KEYS_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    principal: _common_pb2.Principal
    permission_keys: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, project_id: _Optional[str] = ..., principal: _Optional[_Union[_common_pb2.Principal, _Mapping]] = ..., permission_keys: _Optional[_Iterable[str]] = ...) -> None: ...

class CheckPermissionsResponse(_message.Message):
    __slots__ = ("allowed",)
    class AllowedEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: bool
        def __init__(self, key: _Optional[str] = ..., value: _Optional[bool] = ...) -> None: ...
    ALLOWED_FIELD_NUMBER: _ClassVar[int]
    allowed: _containers.ScalarMap[str, bool]
    def __init__(self, allowed: _Optional[_Mapping[str, bool]] = ...) -> None: ...

class CheckPermissionForPrincipalsRequest(_message.Message):
    __slots__ = ("project_id", "principals", "permission_key")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    PRINCIPALS_FIELD_NUMBER: _ClassVar[int]
    PERMISSION_KEY_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    principals: _containers.RepeatedCompositeFieldContainer[_common_pb2.Principal]
    permission_key: str
    def __init__(self, project_id: _Optional[str] = ..., principals: _Optional[_Iterable[_Union[_common_pb2.Principal, _Mapping]]] = ..., permission_key: _Optional[str] = ...) -> None: ...

class CheckPermissionForPrincipalsResponse(_message.Message):
    __slots__ = ("allowed",)
    class AllowedEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: bool
        def __init__(self, key: _Optional[str] = ..., value: _Optional[bool] = ...) -> None: ...
    ALLOWED_FIELD_NUMBER: _ClassVar[int]
    allowed: _containers.ScalarMap[str, bool]
    def __init__(self, allowed: _Optional[_Mapping[str, bool]] = ...) -> None: ...

class ListEffectivePermissionsRequest(_message.Message):
    __slots__ = ("project_id", "principal")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    PRINCIPAL_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    principal: _common_pb2.Principal
    def __init__(self, project_id: _Optional[str] = ..., principal: _Optional[_Union[_common_pb2.Principal, _Mapping]] = ...) -> None: ...

class ListEffectivePermissionsResponse(_message.Message):
    __slots__ = ("permission_keys", "service_disabled_permission_keys")
    PERMISSION_KEYS_FIELD_NUMBER: _ClassVar[int]
    SERVICE_DISABLED_PERMISSION_KEYS_FIELD_NUMBER: _ClassVar[int]
    permission_keys: _containers.RepeatedScalarFieldContainer[str]
    service_disabled_permission_keys: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, permission_keys: _Optional[_Iterable[str]] = ..., service_disabled_permission_keys: _Optional[_Iterable[str]] = ...) -> None: ...
