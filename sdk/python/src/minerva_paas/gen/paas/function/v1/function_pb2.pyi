import datetime

from google.protobuf import field_mask_pb2 as _field_mask_pb2
from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.common.v1 import status_pb2 as _status_pb2
from minerva_paas.gen.paas.api.v1 import options_pb2 as _options_pb2
from minerva_paas.gen.paas.application.v1 import application_pb2 as _application_pb2
from minerva_paas.gen.paas.application.v1 import job_pb2 as _job_pb2
from minerva_paas.gen.paas.build.v1 import build_pb2 as _build_pb2
from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class FunctionAuth(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    FUNCTION_AUTH_UNSPECIFIED: _ClassVar[FunctionAuth]
    FUNCTION_AUTH_IAM: _ClassVar[FunctionAuth]
    FUNCTION_AUTH_PUBLIC: _ClassVar[FunctionAuth]

class FunctionTriggerType(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    FUNCTION_TRIGGER_TYPE_UNSPECIFIED: _ClassVar[FunctionTriggerType]
    FUNCTION_TRIGGER_TYPE_PUBSUB: _ClassVar[FunctionTriggerType]
FUNCTION_AUTH_UNSPECIFIED: FunctionAuth
FUNCTION_AUTH_IAM: FunctionAuth
FUNCTION_AUTH_PUBLIC: FunctionAuth
FUNCTION_TRIGGER_TYPE_UNSPECIFIED: FunctionTriggerType
FUNCTION_TRIGGER_TYPE_PUBSUB: FunctionTriggerType

class FunctionScaling(_message.Message):
    __slots__ = ("min_instances", "max_instances")
    MIN_INSTANCES_FIELD_NUMBER: _ClassVar[int]
    MAX_INSTANCES_FIELD_NUMBER: _ClassVar[int]
    min_instances: int
    max_instances: int
    def __init__(self, min_instances: _Optional[int] = ..., max_instances: _Optional[int] = ...) -> None: ...

class FunctionSchedule(_message.Message):
    __slots__ = ("name", "cron", "method", "path", "headers", "body")
    class HeadersEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    NAME_FIELD_NUMBER: _ClassVar[int]
    CRON_FIELD_NUMBER: _ClassVar[int]
    METHOD_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    HEADERS_FIELD_NUMBER: _ClassVar[int]
    BODY_FIELD_NUMBER: _ClassVar[int]
    name: str
    cron: str
    method: str
    path: str
    headers: _containers.ScalarMap[str, str]
    body: str
    def __init__(self, name: _Optional[str] = ..., cron: _Optional[str] = ..., method: _Optional[str] = ..., path: _Optional[str] = ..., headers: _Optional[_Mapping[str, str]] = ..., body: _Optional[str] = ...) -> None: ...

class FunctionTrigger(_message.Message):
    __slots__ = ("name", "type", "topic", "subscription", "batch_size", "path")
    NAME_FIELD_NUMBER: _ClassVar[int]
    TYPE_FIELD_NUMBER: _ClassVar[int]
    TOPIC_FIELD_NUMBER: _ClassVar[int]
    SUBSCRIPTION_FIELD_NUMBER: _ClassVar[int]
    BATCH_SIZE_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    name: str
    type: FunctionTriggerType
    topic: str
    subscription: str
    batch_size: int
    path: str
    def __init__(self, name: _Optional[str] = ..., type: _Optional[_Union[FunctionTriggerType, str]] = ..., topic: _Optional[str] = ..., subscription: _Optional[str] = ..., batch_size: _Optional[int] = ..., path: _Optional[str] = ...) -> None: ...

class FunctionSettings(_message.Message):
    __slots__ = ("display_name", "concurrency", "timeout_seconds", "scaling", "resources", "invocation_auth", "schedules", "triggers")
    DISPLAY_NAME_FIELD_NUMBER: _ClassVar[int]
    CONCURRENCY_FIELD_NUMBER: _ClassVar[int]
    TIMEOUT_SECONDS_FIELD_NUMBER: _ClassVar[int]
    SCALING_FIELD_NUMBER: _ClassVar[int]
    RESOURCES_FIELD_NUMBER: _ClassVar[int]
    INVOCATION_AUTH_FIELD_NUMBER: _ClassVar[int]
    SCHEDULES_FIELD_NUMBER: _ClassVar[int]
    TRIGGERS_FIELD_NUMBER: _ClassVar[int]
    display_name: str
    concurrency: int
    timeout_seconds: int
    scaling: FunctionScaling
    resources: _application_pb2.ResourceRequirements
    invocation_auth: FunctionAuth
    schedules: _containers.RepeatedCompositeFieldContainer[FunctionSchedule]
    triggers: _containers.RepeatedCompositeFieldContainer[FunctionTrigger]
    def __init__(self, display_name: _Optional[str] = ..., concurrency: _Optional[int] = ..., timeout_seconds: _Optional[int] = ..., scaling: _Optional[_Union[FunctionScaling, _Mapping]] = ..., resources: _Optional[_Union[_application_pb2.ResourceRequirements, _Mapping]] = ..., invocation_auth: _Optional[_Union[FunctionAuth, str]] = ..., schedules: _Optional[_Iterable[_Union[FunctionSchedule, _Mapping]]] = ..., triggers: _Optional[_Iterable[_Union[FunctionTrigger, _Mapping]]] = ...) -> None: ...

class FunctionCondition(_message.Message):
    __slots__ = ("type", "status", "reason", "message")
    TYPE_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    type: str
    status: str
    reason: str
    message: str
    def __init__(self, type: _Optional[str] = ..., status: _Optional[str] = ..., reason: _Optional[str] = ..., message: _Optional[str] = ...) -> None: ...

class FunctionTriggerStatus(_message.Message):
    __slots__ = ("name", "state", "message", "last_transition_time", "last_dropped_time")
    NAME_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    LAST_TRANSITION_TIME_FIELD_NUMBER: _ClassVar[int]
    LAST_DROPPED_TIME_FIELD_NUMBER: _ClassVar[int]
    name: str
    state: str
    message: str
    last_transition_time: _timestamp_pb2.Timestamp
    last_dropped_time: _timestamp_pb2.Timestamp
    def __init__(self, name: _Optional[str] = ..., state: _Optional[str] = ..., message: _Optional[str] = ..., last_transition_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., last_dropped_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class Function(_message.Message):
    __slots__ = ("function_id", "project_id", "environment_id", "name", "settings", "active_version_ref", "current_version_ref", "hostname", "conditions", "create_time", "trigger_statuses", "etag", "status", "labels")
    class LabelsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    FUNCTION_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    SETTINGS_FIELD_NUMBER: _ClassVar[int]
    ACTIVE_VERSION_REF_FIELD_NUMBER: _ClassVar[int]
    CURRENT_VERSION_REF_FIELD_NUMBER: _ClassVar[int]
    HOSTNAME_FIELD_NUMBER: _ClassVar[int]
    CONDITIONS_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    TRIGGER_STATUSES_FIELD_NUMBER: _ClassVar[int]
    ETAG_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    LABELS_FIELD_NUMBER: _ClassVar[int]
    function_id: str
    project_id: str
    environment_id: str
    name: str
    settings: FunctionSettings
    active_version_ref: str
    current_version_ref: str
    hostname: str
    conditions: _containers.RepeatedCompositeFieldContainer[FunctionCondition]
    create_time: _timestamp_pb2.Timestamp
    trigger_statuses: _containers.RepeatedCompositeFieldContainer[FunctionTriggerStatus]
    etag: str
    status: _status_pb2.ResourceStatus
    labels: _containers.ScalarMap[str, str]
    def __init__(self, function_id: _Optional[str] = ..., project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., name: _Optional[str] = ..., settings: _Optional[_Union[FunctionSettings, _Mapping]] = ..., active_version_ref: _Optional[str] = ..., current_version_ref: _Optional[str] = ..., hostname: _Optional[str] = ..., conditions: _Optional[_Iterable[_Union[FunctionCondition, _Mapping]]] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., trigger_statuses: _Optional[_Iterable[_Union[FunctionTriggerStatus, _Mapping]]] = ..., etag: _Optional[str] = ..., status: _Optional[_Union[_status_pb2.ResourceStatus, _Mapping]] = ..., labels: _Optional[_Mapping[str, str]] = ...) -> None: ...

class FunctionContainer(_message.Message):
    __slots__ = ("command", "args", "env")
    COMMAND_FIELD_NUMBER: _ClassVar[int]
    ARGS_FIELD_NUMBER: _ClassVar[int]
    ENV_FIELD_NUMBER: _ClassVar[int]
    command: _containers.RepeatedScalarFieldContainer[str]
    args: _containers.RepeatedScalarFieldContainer[str]
    env: _containers.RepeatedCompositeFieldContainer[_job_pb2.EnvVar]
    def __init__(self, command: _Optional[_Iterable[str]] = ..., args: _Optional[_Iterable[str]] = ..., env: _Optional[_Iterable[_Union[_job_pb2.EnvVar, _Mapping]]] = ...) -> None: ...

class FunctionVersion(_message.Message):
    __slots__ = ("function_version_id", "function_id", "project_id", "environment_id", "build_id", "entry_point", "container", "config_ref", "status", "conditions", "create_time")
    FUNCTION_VERSION_ID_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    BUILD_ID_FIELD_NUMBER: _ClassVar[int]
    ENTRY_POINT_FIELD_NUMBER: _ClassVar[int]
    CONTAINER_FIELD_NUMBER: _ClassVar[int]
    CONFIG_REF_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    CONDITIONS_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    function_version_id: str
    function_id: str
    project_id: str
    environment_id: str
    build_id: str
    entry_point: str
    container: FunctionContainer
    config_ref: str
    status: _status_pb2.ResourceStatus
    conditions: _containers.RepeatedCompositeFieldContainer[FunctionCondition]
    create_time: _timestamp_pb2.Timestamp
    def __init__(self, function_version_id: _Optional[str] = ..., function_id: _Optional[str] = ..., project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., build_id: _Optional[str] = ..., entry_point: _Optional[str] = ..., container: _Optional[_Union[FunctionContainer, _Mapping]] = ..., config_ref: _Optional[str] = ..., status: _Optional[_Union[_status_pb2.ResourceStatus, _Mapping]] = ..., conditions: _Optional[_Iterable[_Union[FunctionCondition, _Mapping]]] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class CreateFunctionRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "name", "settings", "labels")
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
    SETTINGS_FIELD_NUMBER: _ClassVar[int]
    LABELS_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    name: str
    settings: FunctionSettings
    labels: _containers.ScalarMap[str, str]
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., name: _Optional[str] = ..., settings: _Optional[_Union[FunctionSettings, _Mapping]] = ..., labels: _Optional[_Mapping[str, str]] = ...) -> None: ...

class GetFunctionRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "function_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    function_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., function_id: _Optional[str] = ...) -> None: ...

class ListFunctionsRequest(_message.Message):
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

class ListFunctionsResponse(_message.Message):
    __slots__ = ("functions", "next_page_token")
    FUNCTIONS_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    functions: _containers.RepeatedCompositeFieldContainer[Function]
    next_page_token: str
    def __init__(self, functions: _Optional[_Iterable[_Union[Function, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class UpdateFunctionRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "function_id", "resource", "update_mask")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_ID_FIELD_NUMBER: _ClassVar[int]
    RESOURCE_FIELD_NUMBER: _ClassVar[int]
    UPDATE_MASK_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    function_id: str
    resource: Function
    update_mask: _field_mask_pb2.FieldMask
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., function_id: _Optional[str] = ..., resource: _Optional[_Union[Function, _Mapping]] = ..., update_mask: _Optional[_Union[_field_mask_pb2.FieldMask, _Mapping]] = ...) -> None: ...

class DeleteFunctionRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "function_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    function_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., function_id: _Optional[str] = ...) -> None: ...

class DeleteFunctionResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class CreateFunctionVersionRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "function_id", "build_id", "entry_point", "container", "config_ref", "request_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_ID_FIELD_NUMBER: _ClassVar[int]
    BUILD_ID_FIELD_NUMBER: _ClassVar[int]
    ENTRY_POINT_FIELD_NUMBER: _ClassVar[int]
    CONTAINER_FIELD_NUMBER: _ClassVar[int]
    CONFIG_REF_FIELD_NUMBER: _ClassVar[int]
    REQUEST_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    function_id: str
    build_id: str
    entry_point: str
    container: FunctionContainer
    config_ref: str
    request_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., function_id: _Optional[str] = ..., build_id: _Optional[str] = ..., entry_point: _Optional[str] = ..., container: _Optional[_Union[FunctionContainer, _Mapping]] = ..., config_ref: _Optional[str] = ..., request_id: _Optional[str] = ...) -> None: ...

class GetFunctionVersionRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "function_version_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_VERSION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    function_version_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., function_version_id: _Optional[str] = ...) -> None: ...

class ListFunctionVersionsRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "function_id", "page_size", "page_token")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_ID_FIELD_NUMBER: _ClassVar[int]
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    function_id: str
    page_size: int
    page_token: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., function_id: _Optional[str] = ..., page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class ListFunctionVersionsResponse(_message.Message):
    __slots__ = ("versions", "next_page_token")
    VERSIONS_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    versions: _containers.RepeatedCompositeFieldContainer[FunctionVersion]
    next_page_token: str
    def __init__(self, versions: _Optional[_Iterable[_Union[FunctionVersion, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class ActivateFunctionVersionRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "function_id", "function_version_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_ID_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_VERSION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    function_id: str
    function_version_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., function_id: _Optional[str] = ..., function_version_id: _Optional[str] = ...) -> None: ...

class DeployFunctionRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "function_id", "source", "entry_point", "runtime", "container", "config_ref", "request_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_ID_FIELD_NUMBER: _ClassVar[int]
    SOURCE_FIELD_NUMBER: _ClassVar[int]
    ENTRY_POINT_FIELD_NUMBER: _ClassVar[int]
    RUNTIME_FIELD_NUMBER: _ClassVar[int]
    CONTAINER_FIELD_NUMBER: _ClassVar[int]
    CONFIG_REF_FIELD_NUMBER: _ClassVar[int]
    REQUEST_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    function_id: str
    source: _build_pb2.BuildSource
    entry_point: str
    runtime: str
    container: FunctionContainer
    config_ref: str
    request_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., function_id: _Optional[str] = ..., source: _Optional[_Union[_build_pb2.BuildSource, _Mapping]] = ..., entry_point: _Optional[str] = ..., runtime: _Optional[str] = ..., container: _Optional[_Union[FunctionContainer, _Mapping]] = ..., config_ref: _Optional[str] = ..., request_id: _Optional[str] = ...) -> None: ...

class DeployFunctionResponse(_message.Message):
    __slots__ = ("build_id", "function_version_id")
    BUILD_ID_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_VERSION_ID_FIELD_NUMBER: _ClassVar[int]
    build_id: str
    function_version_id: str
    def __init__(self, build_id: _Optional[str] = ..., function_version_id: _Optional[str] = ...) -> None: ...

class GetFunctionSourceRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "function_id", "function_version_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_ID_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_VERSION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    function_id: str
    function_version_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., function_id: _Optional[str] = ..., function_version_id: _Optional[str] = ...) -> None: ...

class GetFunctionSourceResponse(_message.Message):
    __slots__ = ("function_version_id", "files", "runtime", "entry_point")
    FUNCTION_VERSION_ID_FIELD_NUMBER: _ClassVar[int]
    FILES_FIELD_NUMBER: _ClassVar[int]
    RUNTIME_FIELD_NUMBER: _ClassVar[int]
    ENTRY_POINT_FIELD_NUMBER: _ClassVar[int]
    function_version_id: str
    files: _containers.RepeatedCompositeFieldContainer[_build_pb2.InlineFile]
    runtime: str
    entry_point: str
    def __init__(self, function_version_id: _Optional[str] = ..., files: _Optional[_Iterable[_Union[_build_pb2.InlineFile, _Mapping]]] = ..., runtime: _Optional[str] = ..., entry_point: _Optional[str] = ...) -> None: ...

class InvokeFunctionRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "function_id", "method", "path", "headers", "body")
    class HeadersEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_ID_FIELD_NUMBER: _ClassVar[int]
    METHOD_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    HEADERS_FIELD_NUMBER: _ClassVar[int]
    BODY_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    function_id: str
    method: str
    path: str
    headers: _containers.ScalarMap[str, str]
    body: bytes
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., function_id: _Optional[str] = ..., method: _Optional[str] = ..., path: _Optional[str] = ..., headers: _Optional[_Mapping[str, str]] = ..., body: _Optional[bytes] = ...) -> None: ...

class InvokeFunctionResponse(_message.Message):
    __slots__ = ("status_code", "headers", "body", "truncated", "duration_ms")
    class HeadersEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    STATUS_CODE_FIELD_NUMBER: _ClassVar[int]
    HEADERS_FIELD_NUMBER: _ClassVar[int]
    BODY_FIELD_NUMBER: _ClassVar[int]
    TRUNCATED_FIELD_NUMBER: _ClassVar[int]
    DURATION_MS_FIELD_NUMBER: _ClassVar[int]
    status_code: int
    headers: _containers.ScalarMap[str, str]
    body: bytes
    truncated: bool
    duration_ms: int
    def __init__(self, status_code: _Optional[int] = ..., headers: _Optional[_Mapping[str, str]] = ..., body: _Optional[bytes] = ..., truncated: _Optional[bool] = ..., duration_ms: _Optional[int] = ...) -> None: ...
