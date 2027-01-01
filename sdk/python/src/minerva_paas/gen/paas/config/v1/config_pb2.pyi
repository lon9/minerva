import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class DatabaseRef(_message.Message):
    __slots__ = ("name", "database_id", "key")
    NAME_FIELD_NUMBER: _ClassVar[int]
    DATABASE_ID_FIELD_NUMBER: _ClassVar[int]
    KEY_FIELD_NUMBER: _ClassVar[int]
    name: str
    database_id: str
    key: str
    def __init__(self, name: _Optional[str] = ..., database_id: _Optional[str] = ..., key: _Optional[str] = ...) -> None: ...

class KVRef(_message.Message):
    __slots__ = ("name", "kv_store_id", "key")
    NAME_FIELD_NUMBER: _ClassVar[int]
    KV_STORE_ID_FIELD_NUMBER: _ClassVar[int]
    KEY_FIELD_NUMBER: _ClassVar[int]
    name: str
    kv_store_id: str
    key: str
    def __init__(self, name: _Optional[str] = ..., kv_store_id: _Optional[str] = ..., key: _Optional[str] = ...) -> None: ...

class SecretRef(_message.Message):
    __slots__ = ("name", "secret", "version")
    NAME_FIELD_NUMBER: _ClassVar[int]
    SECRET_FIELD_NUMBER: _ClassVar[int]
    VERSION_FIELD_NUMBER: _ClassVar[int]
    name: str
    secret: str
    version: int
    def __init__(self, name: _Optional[str] = ..., secret: _Optional[str] = ..., version: _Optional[int] = ...) -> None: ...

class ConfigRevision(_message.Message):
    __slots__ = ("name", "project_id", "environment_id", "config_name", "revision", "data", "secret_refs", "create_time", "database_refs", "kv_refs")
    class DataEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    NAME_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    CONFIG_NAME_FIELD_NUMBER: _ClassVar[int]
    REVISION_FIELD_NUMBER: _ClassVar[int]
    DATA_FIELD_NUMBER: _ClassVar[int]
    SECRET_REFS_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    DATABASE_REFS_FIELD_NUMBER: _ClassVar[int]
    KV_REFS_FIELD_NUMBER: _ClassVar[int]
    name: str
    project_id: str
    environment_id: str
    config_name: str
    revision: int
    data: _containers.ScalarMap[str, str]
    secret_refs: _containers.RepeatedCompositeFieldContainer[SecretRef]
    create_time: _timestamp_pb2.Timestamp
    database_refs: _containers.RepeatedCompositeFieldContainer[DatabaseRef]
    kv_refs: _containers.RepeatedCompositeFieldContainer[KVRef]
    def __init__(self, name: _Optional[str] = ..., project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., config_name: _Optional[str] = ..., revision: _Optional[int] = ..., data: _Optional[_Mapping[str, str]] = ..., secret_refs: _Optional[_Iterable[_Union[SecretRef, _Mapping]]] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., database_refs: _Optional[_Iterable[_Union[DatabaseRef, _Mapping]]] = ..., kv_refs: _Optional[_Iterable[_Union[KVRef, _Mapping]]] = ...) -> None: ...

class CreateConfigRevisionRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "config_name", "data", "secret_refs", "database_refs", "kv_refs")
    class DataEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    CONFIG_NAME_FIELD_NUMBER: _ClassVar[int]
    DATA_FIELD_NUMBER: _ClassVar[int]
    SECRET_REFS_FIELD_NUMBER: _ClassVar[int]
    DATABASE_REFS_FIELD_NUMBER: _ClassVar[int]
    KV_REFS_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    config_name: str
    data: _containers.ScalarMap[str, str]
    secret_refs: _containers.RepeatedCompositeFieldContainer[SecretRef]
    database_refs: _containers.RepeatedCompositeFieldContainer[DatabaseRef]
    kv_refs: _containers.RepeatedCompositeFieldContainer[KVRef]
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., config_name: _Optional[str] = ..., data: _Optional[_Mapping[str, str]] = ..., secret_refs: _Optional[_Iterable[_Union[SecretRef, _Mapping]]] = ..., database_refs: _Optional[_Iterable[_Union[DatabaseRef, _Mapping]]] = ..., kv_refs: _Optional[_Iterable[_Union[KVRef, _Mapping]]] = ...) -> None: ...

class GetConfigRevisionRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "config_revision_name")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    CONFIG_REVISION_NAME_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    config_revision_name: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., config_revision_name: _Optional[str] = ...) -> None: ...

class ListConfigRevisionsRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "config_name", "page_size", "page_token")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    CONFIG_NAME_FIELD_NUMBER: _ClassVar[int]
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    config_name: str
    page_size: int
    page_token: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., config_name: _Optional[str] = ..., page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class ListConfigRevisionsResponse(_message.Message):
    __slots__ = ("config_revisions", "next_page_token")
    CONFIG_REVISIONS_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    config_revisions: _containers.RepeatedCompositeFieldContainer[ConfigRevision]
    next_page_token: str
    def __init__(self, config_revisions: _Optional[_Iterable[_Union[ConfigRevision, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class DeleteConfigRevisionRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "config_revision_name")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    CONFIG_REVISION_NAME_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    config_revision_name: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., config_revision_name: _Optional[str] = ...) -> None: ...

class DeleteConfigRevisionResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...
