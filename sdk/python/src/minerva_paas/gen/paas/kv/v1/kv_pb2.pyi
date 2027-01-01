import datetime

from google.protobuf import field_mask_pb2 as _field_mask_pb2
from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.common.v1 import status_pb2 as _status_pb2
from minerva_paas.gen.paas.api.v1 import options_pb2 as _options_pb2
from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class KVPlan(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    KV_PLAN_UNSPECIFIED: _ClassVar[KVPlan]
    KV_PLAN_NANO: _ClassVar[KVPlan]
    KV_PLAN_SMALL: _ClassVar[KVPlan]
    KV_PLAN_MEDIUM: _ClassVar[KVPlan]

class KVEvictionPolicy(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    KV_EVICTION_POLICY_UNSPECIFIED: _ClassVar[KVEvictionPolicy]
    KV_EVICTION_POLICY_ALLKEYS_LRU: _ClassVar[KVEvictionPolicy]
    KV_EVICTION_POLICY_VOLATILE_LRU: _ClassVar[KVEvictionPolicy]
    KV_EVICTION_POLICY_NOEVICTION: _ClassVar[KVEvictionPolicy]
KV_PLAN_UNSPECIFIED: KVPlan
KV_PLAN_NANO: KVPlan
KV_PLAN_SMALL: KVPlan
KV_PLAN_MEDIUM: KVPlan
KV_EVICTION_POLICY_UNSPECIFIED: KVEvictionPolicy
KV_EVICTION_POLICY_ALLKEYS_LRU: KVEvictionPolicy
KV_EVICTION_POLICY_VOLATILE_LRU: KVEvictionPolicy
KV_EVICTION_POLICY_NOEVICTION: KVEvictionPolicy

class KVEndpoint(_message.Message):
    __slots__ = ("host", "port")
    HOST_FIELD_NUMBER: _ClassVar[int]
    PORT_FIELD_NUMBER: _ClassVar[int]
    host: str
    port: int
    def __init__(self, host: _Optional[str] = ..., port: _Optional[int] = ...) -> None: ...

class KVStatus(_message.Message):
    __slots__ = ("phase", "reason", "message", "endpoint")
    PHASE_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    ENDPOINT_FIELD_NUMBER: _ClassVar[int]
    phase: _status_pb2.ResourcePhase
    reason: str
    message: str
    endpoint: KVEndpoint
    def __init__(self, phase: _Optional[_Union[_status_pb2.ResourcePhase, str]] = ..., reason: _Optional[str] = ..., message: _Optional[str] = ..., endpoint: _Optional[_Union[KVEndpoint, _Mapping]] = ...) -> None: ...

class KVStore(_message.Message):
    __slots__ = ("kv_store_id", "project_id", "environment_id", "display_name", "plan", "eviction_policy", "suspended", "status", "create_time", "name", "etag", "labels")
    class LabelsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    KV_STORE_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DISPLAY_NAME_FIELD_NUMBER: _ClassVar[int]
    PLAN_FIELD_NUMBER: _ClassVar[int]
    EVICTION_POLICY_FIELD_NUMBER: _ClassVar[int]
    SUSPENDED_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    ETAG_FIELD_NUMBER: _ClassVar[int]
    LABELS_FIELD_NUMBER: _ClassVar[int]
    kv_store_id: str
    project_id: str
    environment_id: str
    display_name: str
    plan: KVPlan
    eviction_policy: KVEvictionPolicy
    suspended: bool
    status: KVStatus
    create_time: _timestamp_pb2.Timestamp
    name: str
    etag: str
    labels: _containers.ScalarMap[str, str]
    def __init__(self, kv_store_id: _Optional[str] = ..., project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., display_name: _Optional[str] = ..., plan: _Optional[_Union[KVPlan, str]] = ..., eviction_policy: _Optional[_Union[KVEvictionPolicy, str]] = ..., suspended: _Optional[bool] = ..., status: _Optional[_Union[KVStatus, _Mapping]] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., name: _Optional[str] = ..., etag: _Optional[str] = ..., labels: _Optional[_Mapping[str, str]] = ...) -> None: ...

class CreateKVStoreRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "name", "display_name", "plan", "eviction_policy", "labels")
    class LabelsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    DISPLAY_NAME_FIELD_NUMBER: _ClassVar[int]
    PLAN_FIELD_NUMBER: _ClassVar[int]
    EVICTION_POLICY_FIELD_NUMBER: _ClassVar[int]
    LABELS_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    name: str
    display_name: str
    plan: KVPlan
    eviction_policy: KVEvictionPolicy
    labels: _containers.ScalarMap[str, str]
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., name: _Optional[str] = ..., display_name: _Optional[str] = ..., plan: _Optional[_Union[KVPlan, str]] = ..., eviction_policy: _Optional[_Union[KVEvictionPolicy, str]] = ..., labels: _Optional[_Mapping[str, str]] = ...) -> None: ...

class GetKVStoreRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "kv_store_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    KV_STORE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    kv_store_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., kv_store_id: _Optional[str] = ...) -> None: ...

class ListKVStoresRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "page_size", "page_token", "name")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    page_size: int
    page_token: str
    name: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., page_size: _Optional[int] = ..., page_token: _Optional[str] = ..., name: _Optional[str] = ...) -> None: ...

class ListKVStoresResponse(_message.Message):
    __slots__ = ("kv_stores", "next_page_token")
    KV_STORES_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    kv_stores: _containers.RepeatedCompositeFieldContainer[KVStore]
    next_page_token: str
    def __init__(self, kv_stores: _Optional[_Iterable[_Union[KVStore, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class UpdateKVStoreRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "kv_store_id", "resource", "update_mask")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    KV_STORE_ID_FIELD_NUMBER: _ClassVar[int]
    RESOURCE_FIELD_NUMBER: _ClassVar[int]
    UPDATE_MASK_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    kv_store_id: str
    resource: KVStore
    update_mask: _field_mask_pb2.FieldMask
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., kv_store_id: _Optional[str] = ..., resource: _Optional[_Union[KVStore, _Mapping]] = ..., update_mask: _Optional[_Union[_field_mask_pb2.FieldMask, _Mapping]] = ...) -> None: ...

class DeleteKVStoreRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "kv_store_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    KV_STORE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    kv_store_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., kv_store_id: _Optional[str] = ...) -> None: ...

class DeleteKVStoreResponse(_message.Message):
    __slots__ = ("referencing_config_revisions",)
    REFERENCING_CONFIG_REVISIONS_FIELD_NUMBER: _ClassVar[int]
    referencing_config_revisions: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, referencing_config_revisions: _Optional[_Iterable[str]] = ...) -> None: ...

class StopKVStoreRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "kv_store_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    KV_STORE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    kv_store_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., kv_store_id: _Optional[str] = ...) -> None: ...

class StartKVStoreRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "kv_store_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    KV_STORE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    kv_store_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., kv_store_id: _Optional[str] = ...) -> None: ...

class GetConnectionInfoRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "kv_store_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    KV_STORE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    kv_store_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., kv_store_id: _Optional[str] = ...) -> None: ...

class ConnectionInfo(_message.Message):
    __slots__ = ("host", "port", "user", "ca_cert", "uri")
    HOST_FIELD_NUMBER: _ClassVar[int]
    PORT_FIELD_NUMBER: _ClassVar[int]
    USER_FIELD_NUMBER: _ClassVar[int]
    CA_CERT_FIELD_NUMBER: _ClassVar[int]
    URI_FIELD_NUMBER: _ClassVar[int]
    host: str
    port: int
    user: str
    ca_cert: str
    uri: str
    def __init__(self, host: _Optional[str] = ..., port: _Optional[int] = ..., user: _Optional[str] = ..., ca_cert: _Optional[str] = ..., uri: _Optional[str] = ...) -> None: ...

class ReadKVCredentialsRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "kv_store_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    KV_STORE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    kv_store_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., kv_store_id: _Optional[str] = ...) -> None: ...

class KVCredentials(_message.Message):
    __slots__ = ("user", "password", "uri")
    USER_FIELD_NUMBER: _ClassVar[int]
    PASSWORD_FIELD_NUMBER: _ClassVar[int]
    URI_FIELD_NUMBER: _ClassVar[int]
    user: str
    password: str
    uri: str
    def __init__(self, user: _Optional[str] = ..., password: _Optional[str] = ..., uri: _Optional[str] = ...) -> None: ...

class RotateKVCredentialsRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "kv_store_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    KV_STORE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    kv_store_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., kv_store_id: _Optional[str] = ...) -> None: ...

class RotateKVCredentialsResponse(_message.Message):
    __slots__ = ("referencing_config_revisions",)
    REFERENCING_CONFIG_REVISIONS_FIELD_NUMBER: _ClassVar[int]
    referencing_config_revisions: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, referencing_config_revisions: _Optional[_Iterable[str]] = ...) -> None: ...
