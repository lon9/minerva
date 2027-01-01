import datetime

from google.protobuf import field_mask_pb2 as _field_mask_pb2
from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.common.v1 import limits_pb2 as _limits_pb2
from minerva_paas.gen.paas.common.v1 import status_pb2 as _status_pb2
from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class GetLimitsRequest(_message.Message):
    __slots__ = ("project_id",)
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    def __init__(self, project_id: _Optional[str] = ...) -> None: ...

class GetLimitsResponse(_message.Message):
    __slots__ = ("limits",)
    LIMITS_FIELD_NUMBER: _ClassVar[int]
    limits: _containers.RepeatedCompositeFieldContainer[_limits_pb2.ResourceLimit]
    def __init__(self, limits: _Optional[_Iterable[_Union[_limits_pb2.ResourceLimit, _Mapping]]] = ...) -> None: ...

class DnsRecord(_message.Message):
    __slots__ = ("type", "name", "value")
    TYPE_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    VALUE_FIELD_NUMBER: _ClassVar[int]
    type: str
    name: str
    value: str
    def __init__(self, type: _Optional[str] = ..., name: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...

class DomainCheck(_message.Message):
    __slots__ = ("txt_ok", "target_ok", "caa_warning", "check_time")
    TXT_OK_FIELD_NUMBER: _ClassVar[int]
    TARGET_OK_FIELD_NUMBER: _ClassVar[int]
    CAA_WARNING_FIELD_NUMBER: _ClassVar[int]
    CHECK_TIME_FIELD_NUMBER: _ClassVar[int]
    txt_ok: bool
    target_ok: bool
    caa_warning: bool
    check_time: _timestamp_pb2.Timestamp
    def __init__(self, txt_ok: _Optional[bool] = ..., target_ok: _Optional[bool] = ..., caa_warning: _Optional[bool] = ..., check_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class CustomDomain(_message.Message):
    __slots__ = ("custom_domain_id", "project_id", "environment_id", "application_id", "function_id", "hostname", "status", "dns_records", "last_check", "certificate_expire_time", "create_time", "verify_time", "labels", "etag", "task_id")
    class LabelsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    CUSTOM_DOMAIN_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ID_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_ID_FIELD_NUMBER: _ClassVar[int]
    HOSTNAME_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    DNS_RECORDS_FIELD_NUMBER: _ClassVar[int]
    LAST_CHECK_FIELD_NUMBER: _ClassVar[int]
    CERTIFICATE_EXPIRE_TIME_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    VERIFY_TIME_FIELD_NUMBER: _ClassVar[int]
    LABELS_FIELD_NUMBER: _ClassVar[int]
    ETAG_FIELD_NUMBER: _ClassVar[int]
    TASK_ID_FIELD_NUMBER: _ClassVar[int]
    custom_domain_id: str
    project_id: str
    environment_id: str
    application_id: str
    function_id: str
    hostname: str
    status: _status_pb2.ResourceStatus
    dns_records: _containers.RepeatedCompositeFieldContainer[DnsRecord]
    last_check: DomainCheck
    certificate_expire_time: _timestamp_pb2.Timestamp
    create_time: _timestamp_pb2.Timestamp
    verify_time: _timestamp_pb2.Timestamp
    labels: _containers.ScalarMap[str, str]
    etag: str
    task_id: str
    def __init__(self, custom_domain_id: _Optional[str] = ..., project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., application_id: _Optional[str] = ..., function_id: _Optional[str] = ..., hostname: _Optional[str] = ..., status: _Optional[_Union[_status_pb2.ResourceStatus, _Mapping]] = ..., dns_records: _Optional[_Iterable[_Union[DnsRecord, _Mapping]]] = ..., last_check: _Optional[_Union[DomainCheck, _Mapping]] = ..., certificate_expire_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., verify_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., labels: _Optional[_Mapping[str, str]] = ..., etag: _Optional[str] = ..., task_id: _Optional[str] = ...) -> None: ...

class CreateCustomDomainRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "application_id", "function_id", "hostname", "labels", "task_id")
    class LabelsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ID_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_ID_FIELD_NUMBER: _ClassVar[int]
    HOSTNAME_FIELD_NUMBER: _ClassVar[int]
    LABELS_FIELD_NUMBER: _ClassVar[int]
    TASK_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    application_id: str
    function_id: str
    hostname: str
    labels: _containers.ScalarMap[str, str]
    task_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., application_id: _Optional[str] = ..., function_id: _Optional[str] = ..., hostname: _Optional[str] = ..., labels: _Optional[_Mapping[str, str]] = ..., task_id: _Optional[str] = ...) -> None: ...

class UpdateCustomDomainRequest(_message.Message):
    __slots__ = ("project_id", "custom_domain_id", "resource", "update_mask")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    CUSTOM_DOMAIN_ID_FIELD_NUMBER: _ClassVar[int]
    RESOURCE_FIELD_NUMBER: _ClassVar[int]
    UPDATE_MASK_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    custom_domain_id: str
    resource: CustomDomain
    update_mask: _field_mask_pb2.FieldMask
    def __init__(self, project_id: _Optional[str] = ..., custom_domain_id: _Optional[str] = ..., resource: _Optional[_Union[CustomDomain, _Mapping]] = ..., update_mask: _Optional[_Union[_field_mask_pb2.FieldMask, _Mapping]] = ...) -> None: ...

class GetCustomDomainRequest(_message.Message):
    __slots__ = ("project_id", "custom_domain_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    CUSTOM_DOMAIN_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    custom_domain_id: str
    def __init__(self, project_id: _Optional[str] = ..., custom_domain_id: _Optional[str] = ...) -> None: ...

class ListCustomDomainsRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "application_id", "page_size", "page_token", "function_id", "hostname")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ID_FIELD_NUMBER: _ClassVar[int]
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_ID_FIELD_NUMBER: _ClassVar[int]
    HOSTNAME_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    application_id: str
    page_size: int
    page_token: str
    function_id: str
    hostname: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., application_id: _Optional[str] = ..., page_size: _Optional[int] = ..., page_token: _Optional[str] = ..., function_id: _Optional[str] = ..., hostname: _Optional[str] = ...) -> None: ...

class ListCustomDomainsResponse(_message.Message):
    __slots__ = ("custom_domains", "next_page_token")
    CUSTOM_DOMAINS_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    custom_domains: _containers.RepeatedCompositeFieldContainer[CustomDomain]
    next_page_token: str
    def __init__(self, custom_domains: _Optional[_Iterable[_Union[CustomDomain, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class VerifyCustomDomainRequest(_message.Message):
    __slots__ = ("project_id", "custom_domain_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    CUSTOM_DOMAIN_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    custom_domain_id: str
    def __init__(self, project_id: _Optional[str] = ..., custom_domain_id: _Optional[str] = ...) -> None: ...

class DeleteCustomDomainRequest(_message.Message):
    __slots__ = ("project_id", "custom_domain_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    CUSTOM_DOMAIN_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    custom_domain_id: str
    def __init__(self, project_id: _Optional[str] = ..., custom_domain_id: _Optional[str] = ...) -> None: ...

class DeleteCustomDomainResponse(_message.Message):
    __slots__ = ("custom_domain",)
    CUSTOM_DOMAIN_FIELD_NUMBER: _ClassVar[int]
    custom_domain: CustomDomain
    def __init__(self, custom_domain: _Optional[_Union[CustomDomain, _Mapping]] = ...) -> None: ...
