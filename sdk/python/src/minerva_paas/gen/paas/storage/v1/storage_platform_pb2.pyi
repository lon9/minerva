from minerva_paas.gen.paas.storage.v1 import storage_pb2 as _storage_pb2
from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class GetBucketReadCredentialsRequest(_message.Message):
    __slots__ = ("project_id", "bucket_name")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    BUCKET_NAME_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    bucket_name: str
    def __init__(self, project_id: _Optional[str] = ..., bucket_name: _Optional[str] = ...) -> None: ...

class ExpireSystemBucketPrefixRequest(_message.Message):
    __slots__ = ("purpose", "prefix", "expire_after_days")
    PURPOSE_FIELD_NUMBER: _ClassVar[int]
    PREFIX_FIELD_NUMBER: _ClassVar[int]
    EXPIRE_AFTER_DAYS_FIELD_NUMBER: _ClassVar[int]
    purpose: str
    prefix: str
    expire_after_days: int
    def __init__(self, purpose: _Optional[str] = ..., prefix: _Optional[str] = ..., expire_after_days: _Optional[int] = ...) -> None: ...

class ExpireSystemBucketPrefixResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class EnsureSystemBucketRequest(_message.Message):
    __slots__ = ("purpose", "versioning_enabled")
    PURPOSE_FIELD_NUMBER: _ClassVar[int]
    VERSIONING_ENABLED_FIELD_NUMBER: _ClassVar[int]
    purpose: str
    versioning_enabled: bool
    def __init__(self, purpose: _Optional[str] = ..., versioning_enabled: _Optional[bool] = ...) -> None: ...

class EnsureSystemBucketResponse(_message.Message):
    __slots__ = ("bucket_name",)
    BUCKET_NAME_FIELD_NUMBER: _ClassVar[int]
    bucket_name: str
    def __init__(self, bucket_name: _Optional[str] = ...) -> None: ...

class GetSystemBucketCredentialsRequest(_message.Message):
    __slots__ = ("purpose", "accesses", "prefix")
    PURPOSE_FIELD_NUMBER: _ClassVar[int]
    ACCESSES_FIELD_NUMBER: _ClassVar[int]
    PREFIX_FIELD_NUMBER: _ClassVar[int]
    purpose: str
    accesses: _containers.RepeatedScalarFieldContainer[_storage_pb2.DataAccess]
    prefix: str
    def __init__(self, purpose: _Optional[str] = ..., accesses: _Optional[_Iterable[_Union[_storage_pb2.DataAccess, str]]] = ..., prefix: _Optional[str] = ...) -> None: ...
