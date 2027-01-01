import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class PlanAction(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PLAN_ACTION_UNSPECIFIED: _ClassVar[PlanAction]
    PLAN_ACTION_UNCHANGED: _ClassVar[PlanAction]
    PLAN_ACTION_CREATE: _ClassVar[PlanAction]
    PLAN_ACTION_UPDATE: _ClassVar[PlanAction]
    PLAN_ACTION_REPLACE: _ClassVar[PlanAction]

class ApplyStatus(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    APPLY_STATUS_UNSPECIFIED: _ClassVar[ApplyStatus]
    APPLY_STATUS_CREATED: _ClassVar[ApplyStatus]
    APPLY_STATUS_UPDATED: _ClassVar[ApplyStatus]
    APPLY_STATUS_UNCHANGED: _ClassVar[ApplyStatus]
    APPLY_STATUS_PENDING: _ClassVar[ApplyStatus]
    APPLY_STATUS_FAILED: _ClassVar[ApplyStatus]
    APPLY_STATUS_SKIPPED: _ClassVar[ApplyStatus]

class ParameterType(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PARAMETER_TYPE_UNSPECIFIED: _ClassVar[ParameterType]
    PARAMETER_TYPE_STRING: _ClassVar[ParameterType]
    PARAMETER_TYPE_INTEGER: _ClassVar[ParameterType]
    PARAMETER_TYPE_BOOLEAN: _ClassVar[ParameterType]

class TemplateScope(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    TEMPLATE_SCOPE_UNSPECIFIED: _ClassVar[TemplateScope]
    TEMPLATE_SCOPE_PROJECT: _ClassVar[TemplateScope]
    TEMPLATE_SCOPE_ORGANIZATION: _ClassVar[TemplateScope]
    TEMPLATE_SCOPE_COMMON: _ClassVar[TemplateScope]
PLAN_ACTION_UNSPECIFIED: PlanAction
PLAN_ACTION_UNCHANGED: PlanAction
PLAN_ACTION_CREATE: PlanAction
PLAN_ACTION_UPDATE: PlanAction
PLAN_ACTION_REPLACE: PlanAction
APPLY_STATUS_UNSPECIFIED: ApplyStatus
APPLY_STATUS_CREATED: ApplyStatus
APPLY_STATUS_UPDATED: ApplyStatus
APPLY_STATUS_UNCHANGED: ApplyStatus
APPLY_STATUS_PENDING: ApplyStatus
APPLY_STATUS_FAILED: ApplyStatus
APPLY_STATUS_SKIPPED: ApplyStatus
PARAMETER_TYPE_UNSPECIFIED: ParameterType
PARAMETER_TYPE_STRING: ParameterType
PARAMETER_TYPE_INTEGER: ParameterType
PARAMETER_TYPE_BOOLEAN: ParameterType
TEMPLATE_SCOPE_UNSPECIFIED: TemplateScope
TEMPLATE_SCOPE_PROJECT: TemplateScope
TEMPLATE_SCOPE_ORGANIZATION: TemplateScope
TEMPLATE_SCOPE_COMMON: TemplateScope

class PlanManifestRequest(_message.Message):
    __slots__ = ("project_id", "environment", "manifest", "template")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_FIELD_NUMBER: _ClassVar[int]
    MANIFEST_FIELD_NUMBER: _ClassVar[int]
    TEMPLATE_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment: str
    manifest: str
    template: TemplateSource
    def __init__(self, project_id: _Optional[str] = ..., environment: _Optional[str] = ..., manifest: _Optional[str] = ..., template: _Optional[_Union[TemplateSource, _Mapping]] = ...) -> None: ...

class TemplateSource(_message.Message):
    __slots__ = ("template_id", "version", "parameters")
    class ParametersEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    TEMPLATE_ID_FIELD_NUMBER: _ClassVar[int]
    VERSION_FIELD_NUMBER: _ClassVar[int]
    PARAMETERS_FIELD_NUMBER: _ClassVar[int]
    template_id: str
    version: int
    parameters: _containers.ScalarMap[str, str]
    def __init__(self, template_id: _Optional[str] = ..., version: _Optional[int] = ..., parameters: _Optional[_Mapping[str, str]] = ...) -> None: ...

class PlanEntry(_message.Message):
    __slots__ = ("kind", "name", "environment", "action", "changed_paths", "immutable_paths", "release_from", "release_to", "warnings")
    KIND_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_FIELD_NUMBER: _ClassVar[int]
    ACTION_FIELD_NUMBER: _ClassVar[int]
    CHANGED_PATHS_FIELD_NUMBER: _ClassVar[int]
    IMMUTABLE_PATHS_FIELD_NUMBER: _ClassVar[int]
    RELEASE_FROM_FIELD_NUMBER: _ClassVar[int]
    RELEASE_TO_FIELD_NUMBER: _ClassVar[int]
    WARNINGS_FIELD_NUMBER: _ClassVar[int]
    kind: str
    name: str
    environment: str
    action: PlanAction
    changed_paths: _containers.RepeatedScalarFieldContainer[str]
    immutable_paths: _containers.RepeatedScalarFieldContainer[str]
    release_from: str
    release_to: str
    warnings: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, kind: _Optional[str] = ..., name: _Optional[str] = ..., environment: _Optional[str] = ..., action: _Optional[_Union[PlanAction, str]] = ..., changed_paths: _Optional[_Iterable[str]] = ..., immutable_paths: _Optional[_Iterable[str]] = ..., release_from: _Optional[str] = ..., release_to: _Optional[str] = ..., warnings: _Optional[_Iterable[str]] = ...) -> None: ...

class MissingSecret(_message.Message):
    __slots__ = ("name", "version", "exists", "next_version", "declared", "description")
    NAME_FIELD_NUMBER: _ClassVar[int]
    VERSION_FIELD_NUMBER: _ClassVar[int]
    EXISTS_FIELD_NUMBER: _ClassVar[int]
    NEXT_VERSION_FIELD_NUMBER: _ClassVar[int]
    DECLARED_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    name: str
    version: int
    exists: bool
    next_version: int
    declared: bool
    description: str
    def __init__(self, name: _Optional[str] = ..., version: _Optional[int] = ..., exists: _Optional[bool] = ..., next_version: _Optional[int] = ..., declared: _Optional[bool] = ..., description: _Optional[str] = ...) -> None: ...

class PlanManifestResponse(_message.Message):
    __slots__ = ("plan_hash", "entries", "disabled_services", "missing_secrets", "has_changes", "expanded_manifest")
    PLAN_HASH_FIELD_NUMBER: _ClassVar[int]
    ENTRIES_FIELD_NUMBER: _ClassVar[int]
    DISABLED_SERVICES_FIELD_NUMBER: _ClassVar[int]
    MISSING_SECRETS_FIELD_NUMBER: _ClassVar[int]
    HAS_CHANGES_FIELD_NUMBER: _ClassVar[int]
    EXPANDED_MANIFEST_FIELD_NUMBER: _ClassVar[int]
    plan_hash: str
    entries: _containers.RepeatedCompositeFieldContainer[PlanEntry]
    disabled_services: _containers.RepeatedScalarFieldContainer[str]
    missing_secrets: _containers.RepeatedCompositeFieldContainer[MissingSecret]
    has_changes: bool
    expanded_manifest: str
    def __init__(self, plan_hash: _Optional[str] = ..., entries: _Optional[_Iterable[_Union[PlanEntry, _Mapping]]] = ..., disabled_services: _Optional[_Iterable[str]] = ..., missing_secrets: _Optional[_Iterable[_Union[MissingSecret, _Mapping]]] = ..., has_changes: _Optional[bool] = ..., expanded_manifest: _Optional[str] = ...) -> None: ...

class ApplyManifestRequest(_message.Message):
    __slots__ = ("project_id", "environment", "manifest", "plan_hash", "template")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_FIELD_NUMBER: _ClassVar[int]
    MANIFEST_FIELD_NUMBER: _ClassVar[int]
    PLAN_HASH_FIELD_NUMBER: _ClassVar[int]
    TEMPLATE_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment: str
    manifest: str
    plan_hash: str
    template: TemplateSource
    def __init__(self, project_id: _Optional[str] = ..., environment: _Optional[str] = ..., manifest: _Optional[str] = ..., plan_hash: _Optional[str] = ..., template: _Optional[_Union[TemplateSource, _Mapping]] = ...) -> None: ...

class ResourceResult(_message.Message):
    __slots__ = ("kind", "name", "environment", "status", "message")
    KIND_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    kind: str
    name: str
    environment: str
    status: ApplyStatus
    message: str
    def __init__(self, kind: _Optional[str] = ..., name: _Optional[str] = ..., environment: _Optional[str] = ..., status: _Optional[_Union[ApplyStatus, str]] = ..., message: _Optional[str] = ...) -> None: ...

class ApplyStarted(_message.Message):
    __slots__ = ("total",)
    TOTAL_FIELD_NUMBER: _ClassVar[int]
    total: int
    def __init__(self, total: _Optional[int] = ...) -> None: ...

class ApplyHeartbeat(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ApplyFinished(_message.Message):
    __slots__ = ("converged", "message")
    CONVERGED_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    converged: bool
    message: str
    def __init__(self, converged: _Optional[bool] = ..., message: _Optional[str] = ...) -> None: ...

class ApplyManifestResponse(_message.Message):
    __slots__ = ("started", "heartbeat", "result", "finished")
    STARTED_FIELD_NUMBER: _ClassVar[int]
    HEARTBEAT_FIELD_NUMBER: _ClassVar[int]
    RESULT_FIELD_NUMBER: _ClassVar[int]
    FINISHED_FIELD_NUMBER: _ClassVar[int]
    started: ApplyStarted
    heartbeat: ApplyHeartbeat
    result: ResourceResult
    finished: ApplyFinished
    def __init__(self, started: _Optional[_Union[ApplyStarted, _Mapping]] = ..., heartbeat: _Optional[_Union[ApplyHeartbeat, _Mapping]] = ..., result: _Optional[_Union[ResourceResult, _Mapping]] = ..., finished: _Optional[_Union[ApplyFinished, _Mapping]] = ...) -> None: ...

class TemplateParameter(_message.Message):
    __slots__ = ("name", "type", "description", "default_value")
    NAME_FIELD_NUMBER: _ClassVar[int]
    TYPE_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    DEFAULT_VALUE_FIELD_NUMBER: _ClassVar[int]
    name: str
    type: ParameterType
    description: str
    default_value: str
    def __init__(self, name: _Optional[str] = ..., type: _Optional[_Union[ParameterType, str]] = ..., description: _Optional[str] = ..., default_value: _Optional[str] = ...) -> None: ...

class Template(_message.Message):
    __slots__ = ("template_id", "project_id", "name", "description", "latest_version", "created_by", "create_time", "update_time", "scope", "published_version")
    TEMPLATE_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    LATEST_VERSION_FIELD_NUMBER: _ClassVar[int]
    CREATED_BY_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    UPDATE_TIME_FIELD_NUMBER: _ClassVar[int]
    SCOPE_FIELD_NUMBER: _ClassVar[int]
    PUBLISHED_VERSION_FIELD_NUMBER: _ClassVar[int]
    template_id: str
    project_id: str
    name: str
    description: str
    latest_version: int
    created_by: str
    create_time: _timestamp_pb2.Timestamp
    update_time: _timestamp_pb2.Timestamp
    scope: TemplateScope
    published_version: int
    def __init__(self, template_id: _Optional[str] = ..., project_id: _Optional[str] = ..., name: _Optional[str] = ..., description: _Optional[str] = ..., latest_version: _Optional[int] = ..., created_by: _Optional[str] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., update_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., scope: _Optional[_Union[TemplateScope, str]] = ..., published_version: _Optional[int] = ...) -> None: ...

class TemplateVersion(_message.Message):
    __slots__ = ("template_id", "version", "parameters", "manifest", "created_by", "create_time")
    TEMPLATE_ID_FIELD_NUMBER: _ClassVar[int]
    VERSION_FIELD_NUMBER: _ClassVar[int]
    PARAMETERS_FIELD_NUMBER: _ClassVar[int]
    MANIFEST_FIELD_NUMBER: _ClassVar[int]
    CREATED_BY_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    template_id: str
    version: int
    parameters: _containers.RepeatedCompositeFieldContainer[TemplateParameter]
    manifest: str
    created_by: str
    create_time: _timestamp_pb2.Timestamp
    def __init__(self, template_id: _Optional[str] = ..., version: _Optional[int] = ..., parameters: _Optional[_Iterable[_Union[TemplateParameter, _Mapping]]] = ..., manifest: _Optional[str] = ..., created_by: _Optional[str] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class CreateTemplateRequest(_message.Message):
    __slots__ = ("project_id", "name", "description", "parameters", "manifest")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    PARAMETERS_FIELD_NUMBER: _ClassVar[int]
    MANIFEST_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    name: str
    description: str
    parameters: _containers.RepeatedCompositeFieldContainer[TemplateParameter]
    manifest: str
    def __init__(self, project_id: _Optional[str] = ..., name: _Optional[str] = ..., description: _Optional[str] = ..., parameters: _Optional[_Iterable[_Union[TemplateParameter, _Mapping]]] = ..., manifest: _Optional[str] = ...) -> None: ...

class AddTemplateVersionRequest(_message.Message):
    __slots__ = ("project_id", "template_id", "parameters", "manifest")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    TEMPLATE_ID_FIELD_NUMBER: _ClassVar[int]
    PARAMETERS_FIELD_NUMBER: _ClassVar[int]
    MANIFEST_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    template_id: str
    parameters: _containers.RepeatedCompositeFieldContainer[TemplateParameter]
    manifest: str
    def __init__(self, project_id: _Optional[str] = ..., template_id: _Optional[str] = ..., parameters: _Optional[_Iterable[_Union[TemplateParameter, _Mapping]]] = ..., manifest: _Optional[str] = ...) -> None: ...

class ListTemplatesRequest(_message.Message):
    __slots__ = ("project_id", "page_size", "page_token")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    page_size: int
    page_token: str
    def __init__(self, project_id: _Optional[str] = ..., page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class ListTemplatesResponse(_message.Message):
    __slots__ = ("templates", "next_page_token")
    TEMPLATES_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    templates: _containers.RepeatedCompositeFieldContainer[Template]
    next_page_token: str
    def __init__(self, templates: _Optional[_Iterable[_Union[Template, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class GetTemplateRequest(_message.Message):
    __slots__ = ("project_id", "template_id", "version")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    TEMPLATE_ID_FIELD_NUMBER: _ClassVar[int]
    VERSION_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    template_id: str
    version: int
    def __init__(self, project_id: _Optional[str] = ..., template_id: _Optional[str] = ..., version: _Optional[int] = ...) -> None: ...

class GetTemplateResponse(_message.Message):
    __slots__ = ("template", "version")
    TEMPLATE_FIELD_NUMBER: _ClassVar[int]
    VERSION_FIELD_NUMBER: _ClassVar[int]
    template: Template
    version: TemplateVersion
    def __init__(self, template: _Optional[_Union[Template, _Mapping]] = ..., version: _Optional[_Union[TemplateVersion, _Mapping]] = ...) -> None: ...

class DeleteTemplateRequest(_message.Message):
    __slots__ = ("project_id", "template_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    TEMPLATE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    template_id: str
    def __init__(self, project_id: _Optional[str] = ..., template_id: _Optional[str] = ...) -> None: ...

class DeleteTemplateResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class PublishTemplateRequest(_message.Message):
    __slots__ = ("project_id", "template_id", "version")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    TEMPLATE_ID_FIELD_NUMBER: _ClassVar[int]
    VERSION_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    template_id: str
    version: int
    def __init__(self, project_id: _Optional[str] = ..., template_id: _Optional[str] = ..., version: _Optional[int] = ...) -> None: ...

class UnpublishTemplateRequest(_message.Message):
    __slots__ = ("project_id", "template_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    TEMPLATE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    template_id: str
    def __init__(self, project_id: _Optional[str] = ..., template_id: _Optional[str] = ...) -> None: ...

class UnpublishTemplateResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...
