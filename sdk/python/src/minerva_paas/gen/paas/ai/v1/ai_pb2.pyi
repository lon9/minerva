import datetime

from google.protobuf import field_mask_pb2 as _field_mask_pb2
from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.api.v1 import options_pb2 as _options_pb2
from minerva_paas.gen.paas.common.v1 import status_pb2 as _status_pb2
from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class AiProvider(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    AI_PROVIDER_UNSPECIFIED: _ClassVar[AiProvider]
    AI_PROVIDER_ANTHROPIC: _ClassVar[AiProvider]
    AI_PROVIDER_OPENAI_COMPATIBLE: _ClassVar[AiProvider]

class AiCredentialScope(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    AI_CREDENTIAL_SCOPE_UNSPECIFIED: _ClassVar[AiCredentialScope]
    AI_CREDENTIAL_SCOPE_OPERATOR: _ClassVar[AiCredentialScope]
    AI_CREDENTIAL_SCOPE_ORGANIZATION: _ClassVar[AiCredentialScope]
    AI_CREDENTIAL_SCOPE_PROJECT: _ClassVar[AiCredentialScope]

class ChatRole(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    CHAT_ROLE_UNSPECIFIED: _ClassVar[ChatRole]
    CHAT_ROLE_USER: _ClassVar[ChatRole]
    CHAT_ROLE_ASSISTANT: _ClassVar[ChatRole]
AI_PROVIDER_UNSPECIFIED: AiProvider
AI_PROVIDER_ANTHROPIC: AiProvider
AI_PROVIDER_OPENAI_COMPATIBLE: AiProvider
AI_CREDENTIAL_SCOPE_UNSPECIFIED: AiCredentialScope
AI_CREDENTIAL_SCOPE_OPERATOR: AiCredentialScope
AI_CREDENTIAL_SCOPE_ORGANIZATION: AiCredentialScope
AI_CREDENTIAL_SCOPE_PROJECT: AiCredentialScope
CHAT_ROLE_UNSPECIFIED: ChatRole
CHAT_ROLE_USER: ChatRole
CHAT_ROLE_ASSISTANT: ChatRole

class AiCredential(_message.Message):
    __slots__ = ("ai_credential_id", "scope", "scope_id", "provider", "base_url", "api_key_set", "fast_model", "smart_model", "enabled", "last_verify_time", "last_error", "created_by", "create_time", "update_time", "warnings", "api_key", "etag")
    AI_CREDENTIAL_ID_FIELD_NUMBER: _ClassVar[int]
    SCOPE_FIELD_NUMBER: _ClassVar[int]
    SCOPE_ID_FIELD_NUMBER: _ClassVar[int]
    PROVIDER_FIELD_NUMBER: _ClassVar[int]
    BASE_URL_FIELD_NUMBER: _ClassVar[int]
    API_KEY_SET_FIELD_NUMBER: _ClassVar[int]
    FAST_MODEL_FIELD_NUMBER: _ClassVar[int]
    SMART_MODEL_FIELD_NUMBER: _ClassVar[int]
    ENABLED_FIELD_NUMBER: _ClassVar[int]
    LAST_VERIFY_TIME_FIELD_NUMBER: _ClassVar[int]
    LAST_ERROR_FIELD_NUMBER: _ClassVar[int]
    CREATED_BY_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    UPDATE_TIME_FIELD_NUMBER: _ClassVar[int]
    WARNINGS_FIELD_NUMBER: _ClassVar[int]
    API_KEY_FIELD_NUMBER: _ClassVar[int]
    ETAG_FIELD_NUMBER: _ClassVar[int]
    ai_credential_id: str
    scope: AiCredentialScope
    scope_id: str
    provider: AiProvider
    base_url: str
    api_key_set: bool
    fast_model: str
    smart_model: str
    enabled: bool
    last_verify_time: _timestamp_pb2.Timestamp
    last_error: str
    created_by: str
    create_time: _timestamp_pb2.Timestamp
    update_time: _timestamp_pb2.Timestamp
    warnings: _containers.RepeatedScalarFieldContainer[str]
    api_key: str
    etag: str
    def __init__(self, ai_credential_id: _Optional[str] = ..., scope: _Optional[_Union[AiCredentialScope, str]] = ..., scope_id: _Optional[str] = ..., provider: _Optional[_Union[AiProvider, str]] = ..., base_url: _Optional[str] = ..., api_key_set: _Optional[bool] = ..., fast_model: _Optional[str] = ..., smart_model: _Optional[str] = ..., enabled: _Optional[bool] = ..., last_verify_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., last_error: _Optional[str] = ..., created_by: _Optional[str] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., update_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., warnings: _Optional[_Iterable[str]] = ..., api_key: _Optional[str] = ..., etag: _Optional[str] = ...) -> None: ...

class CreateAiCredentialRequest(_message.Message):
    __slots__ = ("scope", "scope_id", "provider", "base_url", "api_key", "fast_model", "smart_model")
    SCOPE_FIELD_NUMBER: _ClassVar[int]
    SCOPE_ID_FIELD_NUMBER: _ClassVar[int]
    PROVIDER_FIELD_NUMBER: _ClassVar[int]
    BASE_URL_FIELD_NUMBER: _ClassVar[int]
    API_KEY_FIELD_NUMBER: _ClassVar[int]
    FAST_MODEL_FIELD_NUMBER: _ClassVar[int]
    SMART_MODEL_FIELD_NUMBER: _ClassVar[int]
    scope: AiCredentialScope
    scope_id: str
    provider: AiProvider
    base_url: str
    api_key: str
    fast_model: str
    smart_model: str
    def __init__(self, scope: _Optional[_Union[AiCredentialScope, str]] = ..., scope_id: _Optional[str] = ..., provider: _Optional[_Union[AiProvider, str]] = ..., base_url: _Optional[str] = ..., api_key: _Optional[str] = ..., fast_model: _Optional[str] = ..., smart_model: _Optional[str] = ...) -> None: ...

class UpdateAiCredentialRequest(_message.Message):
    __slots__ = ("ai_credential_id", "resource", "update_mask")
    AI_CREDENTIAL_ID_FIELD_NUMBER: _ClassVar[int]
    RESOURCE_FIELD_NUMBER: _ClassVar[int]
    UPDATE_MASK_FIELD_NUMBER: _ClassVar[int]
    ai_credential_id: str
    resource: AiCredential
    update_mask: _field_mask_pb2.FieldMask
    def __init__(self, ai_credential_id: _Optional[str] = ..., resource: _Optional[_Union[AiCredential, _Mapping]] = ..., update_mask: _Optional[_Union[_field_mask_pb2.FieldMask, _Mapping]] = ...) -> None: ...

class DeleteAiCredentialRequest(_message.Message):
    __slots__ = ("ai_credential_id",)
    AI_CREDENTIAL_ID_FIELD_NUMBER: _ClassVar[int]
    ai_credential_id: str
    def __init__(self, ai_credential_id: _Optional[str] = ...) -> None: ...

class DeleteAiCredentialResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class SetAiCredentialEnabledRequest(_message.Message):
    __slots__ = ("ai_credential_id", "enabled")
    AI_CREDENTIAL_ID_FIELD_NUMBER: _ClassVar[int]
    ENABLED_FIELD_NUMBER: _ClassVar[int]
    ai_credential_id: str
    enabled: bool
    def __init__(self, ai_credential_id: _Optional[str] = ..., enabled: _Optional[bool] = ...) -> None: ...

class GetAiCredentialRequest(_message.Message):
    __slots__ = ("ai_credential_id",)
    AI_CREDENTIAL_ID_FIELD_NUMBER: _ClassVar[int]
    ai_credential_id: str
    def __init__(self, ai_credential_id: _Optional[str] = ...) -> None: ...

class ListAiCredentialsRequest(_message.Message):
    __slots__ = ("scope", "scope_id")
    SCOPE_FIELD_NUMBER: _ClassVar[int]
    SCOPE_ID_FIELD_NUMBER: _ClassVar[int]
    scope: AiCredentialScope
    scope_id: str
    def __init__(self, scope: _Optional[_Union[AiCredentialScope, str]] = ..., scope_id: _Optional[str] = ...) -> None: ...

class ListAiCredentialsResponse(_message.Message):
    __slots__ = ("credentials",)
    CREDENTIALS_FIELD_NUMBER: _ClassVar[int]
    credentials: _containers.RepeatedCompositeFieldContainer[AiCredential]
    def __init__(self, credentials: _Optional[_Iterable[_Union[AiCredential, _Mapping]]] = ...) -> None: ...

class VerifyAiCredentialRequest(_message.Message):
    __slots__ = ("ai_credential_id",)
    AI_CREDENTIAL_ID_FIELD_NUMBER: _ClassVar[int]
    ai_credential_id: str
    def __init__(self, ai_credential_id: _Optional[str] = ...) -> None: ...

class GetEffectiveAiCredentialRequest(_message.Message):
    __slots__ = ("project_id",)
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    def __init__(self, project_id: _Optional[str] = ...) -> None: ...

class GetEffectiveAiCredentialResponse(_message.Message):
    __slots__ = ("available", "source_scope", "provider", "fast_model", "smart_model")
    AVAILABLE_FIELD_NUMBER: _ClassVar[int]
    SOURCE_SCOPE_FIELD_NUMBER: _ClassVar[int]
    PROVIDER_FIELD_NUMBER: _ClassVar[int]
    FAST_MODEL_FIELD_NUMBER: _ClassVar[int]
    SMART_MODEL_FIELD_NUMBER: _ClassVar[int]
    available: bool
    source_scope: AiCredentialScope
    provider: AiProvider
    fast_model: str
    smart_model: str
    def __init__(self, available: _Optional[bool] = ..., source_scope: _Optional[_Union[AiCredentialScope, str]] = ..., provider: _Optional[_Union[AiProvider, str]] = ..., fast_model: _Optional[str] = ..., smart_model: _Optional[str] = ...) -> None: ...

class AnalyzeFailureRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "build_id", "release_id", "application_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    BUILD_ID_FIELD_NUMBER: _ClassVar[int]
    RELEASE_ID_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    build_id: str
    release_id: str
    application_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., build_id: _Optional[str] = ..., release_id: _Optional[str] = ..., application_id: _Optional[str] = ...) -> None: ...

class AnalyzeFailureEvidence(_message.Message):
    __slots__ = ("source", "excerpt")
    SOURCE_FIELD_NUMBER: _ClassVar[int]
    EXCERPT_FIELD_NUMBER: _ClassVar[int]
    source: str
    excerpt: str
    def __init__(self, source: _Optional[str] = ..., excerpt: _Optional[str] = ...) -> None: ...

class AnalyzeFailureResult(_message.Message):
    __slots__ = ("summary", "probable_cause", "evidence", "suggestions")
    SUMMARY_FIELD_NUMBER: _ClassVar[int]
    PROBABLE_CAUSE_FIELD_NUMBER: _ClassVar[int]
    EVIDENCE_FIELD_NUMBER: _ClassVar[int]
    SUGGESTIONS_FIELD_NUMBER: _ClassVar[int]
    summary: str
    probable_cause: str
    evidence: _containers.RepeatedCompositeFieldContainer[AnalyzeFailureEvidence]
    suggestions: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, summary: _Optional[str] = ..., probable_cause: _Optional[str] = ..., evidence: _Optional[_Iterable[_Union[AnalyzeFailureEvidence, _Mapping]]] = ..., suggestions: _Optional[_Iterable[str]] = ...) -> None: ...

class GetAiRunRequest(_message.Message):
    __slots__ = ("project_id", "ai_run_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    AI_RUN_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    ai_run_id: str
    def __init__(self, project_id: _Optional[str] = ..., ai_run_id: _Optional[str] = ...) -> None: ...

class AiRun(_message.Message):
    __slots__ = ("ai_run_id", "project_id", "feature", "status", "analysis", "design")
    AI_RUN_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    FEATURE_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    ANALYSIS_FIELD_NUMBER: _ClassVar[int]
    DESIGN_FIELD_NUMBER: _ClassVar[int]
    ai_run_id: str
    project_id: str
    feature: str
    status: _status_pb2.ResourceStatus
    analysis: AnalyzeFailureResult
    design: DesignArchitectureResult
    def __init__(self, ai_run_id: _Optional[str] = ..., project_id: _Optional[str] = ..., feature: _Optional[str] = ..., status: _Optional[_Union[_status_pb2.ResourceStatus, _Mapping]] = ..., analysis: _Optional[_Union[AnalyzeFailureResult, _Mapping]] = ..., design: _Optional[_Union[DesignArchitectureResult, _Mapping]] = ...) -> None: ...

class GetAiUsageRequest(_message.Message):
    __slots__ = ("project_id", "days")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    DAYS_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    days: int
    def __init__(self, project_id: _Optional[str] = ..., days: _Optional[int] = ...) -> None: ...

class AiUsageDay(_message.Message):
    __slots__ = ("day_start_time", "feature", "input_tokens", "output_tokens", "requests")
    DAY_START_TIME_FIELD_NUMBER: _ClassVar[int]
    FEATURE_FIELD_NUMBER: _ClassVar[int]
    INPUT_TOKENS_FIELD_NUMBER: _ClassVar[int]
    OUTPUT_TOKENS_FIELD_NUMBER: _ClassVar[int]
    REQUESTS_FIELD_NUMBER: _ClassVar[int]
    day_start_time: _timestamp_pb2.Timestamp
    feature: str
    input_tokens: int
    output_tokens: int
    requests: int
    def __init__(self, day_start_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., feature: _Optional[str] = ..., input_tokens: _Optional[int] = ..., output_tokens: _Optional[int] = ..., requests: _Optional[int] = ...) -> None: ...

class GetAiUsageResponse(_message.Message):
    __slots__ = ("days",)
    DAYS_FIELD_NUMBER: _ClassVar[int]
    days: _containers.RepeatedCompositeFieldContainer[AiUsageDay]
    def __init__(self, days: _Optional[_Iterable[_Union[AiUsageDay, _Mapping]]] = ...) -> None: ...

class ChatMessage(_message.Message):
    __slots__ = ("role", "text")
    ROLE_FIELD_NUMBER: _ClassVar[int]
    TEXT_FIELD_NUMBER: _ClassVar[int]
    role: ChatRole
    text: str
    def __init__(self, role: _Optional[_Union[ChatRole, str]] = ..., text: _Optional[str] = ...) -> None: ...

class ChatRequest(_message.Message):
    __slots__ = ("project_id", "messages")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    MESSAGES_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    messages: _containers.RepeatedCompositeFieldContainer[ChatMessage]
    def __init__(self, project_id: _Optional[str] = ..., messages: _Optional[_Iterable[_Union[ChatMessage, _Mapping]]] = ...) -> None: ...

class ChatEvent(_message.Message):
    __slots__ = ("text", "tool_call", "tool_result", "done")
    TEXT_FIELD_NUMBER: _ClassVar[int]
    TOOL_CALL_FIELD_NUMBER: _ClassVar[int]
    TOOL_RESULT_FIELD_NUMBER: _ClassVar[int]
    DONE_FIELD_NUMBER: _ClassVar[int]
    text: str
    tool_call: ChatToolCall
    tool_result: ChatToolResult
    done: ChatDone
    def __init__(self, text: _Optional[str] = ..., tool_call: _Optional[_Union[ChatToolCall, _Mapping]] = ..., tool_result: _Optional[_Union[ChatToolResult, _Mapping]] = ..., done: _Optional[_Union[ChatDone, _Mapping]] = ...) -> None: ...

class ChatToolCall(_message.Message):
    __slots__ = ("tool",)
    TOOL_FIELD_NUMBER: _ClassVar[int]
    tool: str
    def __init__(self, tool: _Optional[str] = ...) -> None: ...

class ChatToolResult(_message.Message):
    __slots__ = ("tool", "is_error")
    TOOL_FIELD_NUMBER: _ClassVar[int]
    IS_ERROR_FIELD_NUMBER: _ClassVar[int]
    tool: str
    is_error: bool
    def __init__(self, tool: _Optional[str] = ..., is_error: _Optional[bool] = ...) -> None: ...

class ChatDone(_message.Message):
    __slots__ = ("text", "input_tokens", "output_tokens")
    TEXT_FIELD_NUMBER: _ClassVar[int]
    INPUT_TOKENS_FIELD_NUMBER: _ClassVar[int]
    OUTPUT_TOKENS_FIELD_NUMBER: _ClassVar[int]
    text: str
    input_tokens: int
    output_tokens: int
    def __init__(self, text: _Optional[str] = ..., input_tokens: _Optional[int] = ..., output_tokens: _Optional[int] = ...) -> None: ...

class DesignArchitectureRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "requirements")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    REQUIREMENTS_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    requirements: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., requirements: _Optional[str] = ...) -> None: ...

class DesignPlanEntry(_message.Message):
    __slots__ = ("kind", "name", "action")
    KIND_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    ACTION_FIELD_NUMBER: _ClassVar[int]
    kind: str
    name: str
    action: str
    def __init__(self, kind: _Optional[str] = ..., name: _Optional[str] = ..., action: _Optional[str] = ...) -> None: ...

class DesignArchitectureResult(_message.Message):
    __slots__ = ("summary", "design_notes", "manifest_yaml", "plan", "unsupported", "assumptions", "valid", "errors")
    SUMMARY_FIELD_NUMBER: _ClassVar[int]
    DESIGN_NOTES_FIELD_NUMBER: _ClassVar[int]
    MANIFEST_YAML_FIELD_NUMBER: _ClassVar[int]
    PLAN_FIELD_NUMBER: _ClassVar[int]
    UNSUPPORTED_FIELD_NUMBER: _ClassVar[int]
    ASSUMPTIONS_FIELD_NUMBER: _ClassVar[int]
    VALID_FIELD_NUMBER: _ClassVar[int]
    ERRORS_FIELD_NUMBER: _ClassVar[int]
    summary: str
    design_notes: _containers.RepeatedScalarFieldContainer[str]
    manifest_yaml: str
    plan: _containers.RepeatedCompositeFieldContainer[DesignPlanEntry]
    unsupported: _containers.RepeatedScalarFieldContainer[str]
    assumptions: _containers.RepeatedScalarFieldContainer[str]
    valid: bool
    errors: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, summary: _Optional[str] = ..., design_notes: _Optional[_Iterable[str]] = ..., manifest_yaml: _Optional[str] = ..., plan: _Optional[_Iterable[_Union[DesignPlanEntry, _Mapping]]] = ..., unsupported: _Optional[_Iterable[str]] = ..., assumptions: _Optional[_Iterable[str]] = ..., valid: _Optional[bool] = ..., errors: _Optional[_Iterable[str]] = ...) -> None: ...
