import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class PrincipalType(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PRINCIPAL_TYPE_UNSPECIFIED: _ClassVar[PrincipalType]
    PRINCIPAL_TYPE_USER: _ClassVar[PrincipalType]
    PRINCIPAL_TYPE_SERVICE_ACCOUNT: _ClassVar[PrincipalType]
    PRINCIPAL_TYPE_GROUP: _ClassVar[PrincipalType]
    PRINCIPAL_TYPE_PROJECT_AGENT: _ClassVar[PrincipalType]

class RoleType(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    ROLE_TYPE_UNSPECIFIED: _ClassVar[RoleType]
    ROLE_TYPE_BASIC: _ClassVar[RoleType]
    ROLE_TYPE_PREDEFINED: _ClassVar[RoleType]
    ROLE_TYPE_CUSTOM: _ClassVar[RoleType]

class AccessRequestStatus(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    ACCESS_REQUEST_STATUS_UNSPECIFIED: _ClassVar[AccessRequestStatus]
    ACCESS_REQUEST_STATUS_PENDING: _ClassVar[AccessRequestStatus]
    ACCESS_REQUEST_STATUS_APPROVED: _ClassVar[AccessRequestStatus]
    ACCESS_REQUEST_STATUS_REJECTED: _ClassVar[AccessRequestStatus]
    ACCESS_REQUEST_STATUS_WITHDRAWN: _ClassVar[AccessRequestStatus]
PRINCIPAL_TYPE_UNSPECIFIED: PrincipalType
PRINCIPAL_TYPE_USER: PrincipalType
PRINCIPAL_TYPE_SERVICE_ACCOUNT: PrincipalType
PRINCIPAL_TYPE_GROUP: PrincipalType
PRINCIPAL_TYPE_PROJECT_AGENT: PrincipalType
ROLE_TYPE_UNSPECIFIED: RoleType
ROLE_TYPE_BASIC: RoleType
ROLE_TYPE_PREDEFINED: RoleType
ROLE_TYPE_CUSTOM: RoleType
ACCESS_REQUEST_STATUS_UNSPECIFIED: AccessRequestStatus
ACCESS_REQUEST_STATUS_PENDING: AccessRequestStatus
ACCESS_REQUEST_STATUS_APPROVED: AccessRequestStatus
ACCESS_REQUEST_STATUS_REJECTED: AccessRequestStatus
ACCESS_REQUEST_STATUS_WITHDRAWN: AccessRequestStatus

class Principal(_message.Message):
    __slots__ = ("principal_type", "principal_id")
    PRINCIPAL_TYPE_FIELD_NUMBER: _ClassVar[int]
    PRINCIPAL_ID_FIELD_NUMBER: _ClassVar[int]
    principal_type: PrincipalType
    principal_id: str
    def __init__(self, principal_type: _Optional[_Union[PrincipalType, str]] = ..., principal_id: _Optional[str] = ...) -> None: ...

class User(_message.Message):
    __slots__ = ("user_id", "email", "create_time", "deactivate_time")
    USER_ID_FIELD_NUMBER: _ClassVar[int]
    EMAIL_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    DEACTIVATE_TIME_FIELD_NUMBER: _ClassVar[int]
    user_id: str
    email: str
    create_time: _timestamp_pb2.Timestamp
    deactivate_time: _timestamp_pb2.Timestamp
    def __init__(self, user_id: _Optional[str] = ..., email: _Optional[str] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., deactivate_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class ServiceAccount(_message.Message):
    __slots__ = ("service_account_id", "project_id", "name", "create_time", "labels")
    class LabelsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    SERVICE_ACCOUNT_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    LABELS_FIELD_NUMBER: _ClassVar[int]
    service_account_id: str
    project_id: str
    name: str
    create_time: _timestamp_pb2.Timestamp
    labels: _containers.ScalarMap[str, str]
    def __init__(self, service_account_id: _Optional[str] = ..., project_id: _Optional[str] = ..., name: _Optional[str] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., labels: _Optional[_Mapping[str, str]] = ...) -> None: ...

class Group(_message.Message):
    __slots__ = ("group_id", "project_id", "name", "create_time")
    GROUP_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    group_id: str
    project_id: str
    name: str
    create_time: _timestamp_pb2.Timestamp
    def __init__(self, group_id: _Optional[str] = ..., project_id: _Optional[str] = ..., name: _Optional[str] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class Role(_message.Message):
    __slots__ = ("role_id", "type", "project_id", "name", "permission_keys", "create_time", "etag", "labels")
    class LabelsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    ROLE_ID_FIELD_NUMBER: _ClassVar[int]
    TYPE_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    PERMISSION_KEYS_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    ETAG_FIELD_NUMBER: _ClassVar[int]
    LABELS_FIELD_NUMBER: _ClassVar[int]
    role_id: str
    type: RoleType
    project_id: str
    name: str
    permission_keys: _containers.RepeatedScalarFieldContainer[str]
    create_time: _timestamp_pb2.Timestamp
    etag: str
    labels: _containers.ScalarMap[str, str]
    def __init__(self, role_id: _Optional[str] = ..., type: _Optional[_Union[RoleType, str]] = ..., project_id: _Optional[str] = ..., name: _Optional[str] = ..., permission_keys: _Optional[_Iterable[str]] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., etag: _Optional[str] = ..., labels: _Optional[_Mapping[str, str]] = ...) -> None: ...

class RoleBinding(_message.Message):
    __slots__ = ("role_binding_id", "project_id", "principal", "role_id", "create_time", "system_managed")
    ROLE_BINDING_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    PRINCIPAL_FIELD_NUMBER: _ClassVar[int]
    ROLE_ID_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    SYSTEM_MANAGED_FIELD_NUMBER: _ClassVar[int]
    role_binding_id: str
    project_id: str
    principal: Principal
    role_id: str
    create_time: _timestamp_pb2.Timestamp
    system_managed: bool
    def __init__(self, role_binding_id: _Optional[str] = ..., project_id: _Optional[str] = ..., principal: _Optional[_Union[Principal, _Mapping]] = ..., role_id: _Optional[str] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., system_managed: _Optional[bool] = ...) -> None: ...

class AccessRequest(_message.Message):
    __slots__ = ("access_request_id", "project_id", "requester", "requested_role_id", "status", "reason", "decided_by", "decide_time", "create_time")
    ACCESS_REQUEST_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    REQUESTER_FIELD_NUMBER: _ClassVar[int]
    REQUESTED_ROLE_ID_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    DECIDED_BY_FIELD_NUMBER: _ClassVar[int]
    DECIDE_TIME_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    access_request_id: str
    project_id: str
    requester: Principal
    requested_role_id: str
    status: AccessRequestStatus
    reason: str
    decided_by: str
    decide_time: _timestamp_pb2.Timestamp
    create_time: _timestamp_pb2.Timestamp
    def __init__(self, access_request_id: _Optional[str] = ..., project_id: _Optional[str] = ..., requester: _Optional[_Union[Principal, _Mapping]] = ..., requested_role_id: _Optional[str] = ..., status: _Optional[_Union[AccessRequestStatus, str]] = ..., reason: _Optional[str] = ..., decided_by: _Optional[str] = ..., decide_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...
