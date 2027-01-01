import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.routing.v1 import routing_pb2 as _routing_pb2
from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class ListAllCustomDomainsRequest(_message.Message):
    __slots__ = ("hostname", "project_id", "state", "page_size", "page_token")
    HOSTNAME_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    hostname: str
    project_id: str
    state: str
    page_size: int
    page_token: str
    def __init__(self, hostname: _Optional[str] = ..., project_id: _Optional[str] = ..., state: _Optional[str] = ..., page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class ForceReleaseCustomDomainRequest(_message.Message):
    __slots__ = ("custom_domain_id", "reason")
    CUSTOM_DOMAIN_ID_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    custom_domain_id: str
    reason: str
    def __init__(self, custom_domain_id: _Optional[str] = ..., reason: _Optional[str] = ...) -> None: ...

class BlockedHostname(_message.Message):
    __slots__ = ("hostname", "reason", "create_time")
    HOSTNAME_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    hostname: str
    reason: str
    create_time: _timestamp_pb2.Timestamp
    def __init__(self, hostname: _Optional[str] = ..., reason: _Optional[str] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class BlockHostnameRequest(_message.Message):
    __slots__ = ("hostname", "reason")
    HOSTNAME_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    hostname: str
    reason: str
    def __init__(self, hostname: _Optional[str] = ..., reason: _Optional[str] = ...) -> None: ...

class UnblockHostnameRequest(_message.Message):
    __slots__ = ("hostname",)
    HOSTNAME_FIELD_NUMBER: _ClassVar[int]
    hostname: str
    def __init__(self, hostname: _Optional[str] = ...) -> None: ...

class UnblockHostnameResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListBlockedHostnamesRequest(_message.Message):
    __slots__ = ("page_size", "page_token")
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    page_size: int
    page_token: str
    def __init__(self, page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class ListBlockedHostnamesResponse(_message.Message):
    __slots__ = ("blocked_hostnames", "next_page_token")
    BLOCKED_HOSTNAMES_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    blocked_hostnames: _containers.RepeatedCompositeFieldContainer[BlockedHostname]
    next_page_token: str
    def __init__(self, blocked_hostnames: _Optional[_Iterable[_Union[BlockedHostname, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...
