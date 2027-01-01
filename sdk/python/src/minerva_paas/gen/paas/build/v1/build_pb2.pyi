import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.common.v1 import status_pb2 as _status_pb2
from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class Builder(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    BUILDER_UNSPECIFIED: _ClassVar[Builder]
    BUILDER_BUILDPACKS: _ClassVar[Builder]
    BUILDER_BUILDKIT: _ClassVar[Builder]
BUILDER_UNSPECIFIED: Builder
BUILDER_BUILDPACKS: Builder
BUILDER_BUILDKIT: Builder

class GitSource(_message.Message):
    __slots__ = ("url", "ref", "credential_ref", "context_dir", "dockerfile_path")
    URL_FIELD_NUMBER: _ClassVar[int]
    REF_FIELD_NUMBER: _ClassVar[int]
    CREDENTIAL_REF_FIELD_NUMBER: _ClassVar[int]
    CONTEXT_DIR_FIELD_NUMBER: _ClassVar[int]
    DOCKERFILE_PATH_FIELD_NUMBER: _ClassVar[int]
    url: str
    ref: str
    credential_ref: str
    context_dir: str
    dockerfile_path: str
    def __init__(self, url: _Optional[str] = ..., ref: _Optional[str] = ..., credential_ref: _Optional[str] = ..., context_dir: _Optional[str] = ..., dockerfile_path: _Optional[str] = ...) -> None: ...

class InlineFile(_message.Message):
    __slots__ = ("path", "content")
    PATH_FIELD_NUMBER: _ClassVar[int]
    CONTENT_FIELD_NUMBER: _ClassVar[int]
    path: str
    content: str
    def __init__(self, path: _Optional[str] = ..., content: _Optional[str] = ...) -> None: ...

class InlineSource(_message.Message):
    __slots__ = ("files",)
    FILES_FIELD_NUMBER: _ClassVar[int]
    files: _containers.RepeatedCompositeFieldContainer[InlineFile]
    def __init__(self, files: _Optional[_Iterable[_Union[InlineFile, _Mapping]]] = ...) -> None: ...

class BuildSource(_message.Message):
    __slots__ = ("git", "tarball_object_ref", "existing_image", "inline")
    GIT_FIELD_NUMBER: _ClassVar[int]
    TARBALL_OBJECT_REF_FIELD_NUMBER: _ClassVar[int]
    EXISTING_IMAGE_FIELD_NUMBER: _ClassVar[int]
    INLINE_FIELD_NUMBER: _ClassVar[int]
    git: GitSource
    tarball_object_ref: str
    existing_image: str
    inline: InlineSource
    def __init__(self, git: _Optional[_Union[GitSource, _Mapping]] = ..., tarball_object_ref: _Optional[str] = ..., existing_image: _Optional[str] = ..., inline: _Optional[_Union[InlineSource, _Mapping]] = ...) -> None: ...

class BuildCondition(_message.Message):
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

class Build(_message.Message):
    __slots__ = ("build_id", "project_id", "environment_id", "application_id", "destination_repository", "source", "builder", "timeout_seconds", "status", "image_ref", "resolved_commit", "logs_ref", "start_time", "completion_time", "conditions", "create_time")
    BUILD_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ID_FIELD_NUMBER: _ClassVar[int]
    DESTINATION_REPOSITORY_FIELD_NUMBER: _ClassVar[int]
    SOURCE_FIELD_NUMBER: _ClassVar[int]
    BUILDER_FIELD_NUMBER: _ClassVar[int]
    TIMEOUT_SECONDS_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    IMAGE_REF_FIELD_NUMBER: _ClassVar[int]
    RESOLVED_COMMIT_FIELD_NUMBER: _ClassVar[int]
    LOGS_REF_FIELD_NUMBER: _ClassVar[int]
    START_TIME_FIELD_NUMBER: _ClassVar[int]
    COMPLETION_TIME_FIELD_NUMBER: _ClassVar[int]
    CONDITIONS_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    build_id: str
    project_id: str
    environment_id: str
    application_id: str
    destination_repository: str
    source: BuildSource
    builder: Builder
    timeout_seconds: int
    status: _status_pb2.ResourceStatus
    image_ref: str
    resolved_commit: str
    logs_ref: str
    start_time: _timestamp_pb2.Timestamp
    completion_time: _timestamp_pb2.Timestamp
    conditions: _containers.RepeatedCompositeFieldContainer[BuildCondition]
    create_time: _timestamp_pb2.Timestamp
    def __init__(self, build_id: _Optional[str] = ..., project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., application_id: _Optional[str] = ..., destination_repository: _Optional[str] = ..., source: _Optional[_Union[BuildSource, _Mapping]] = ..., builder: _Optional[_Union[Builder, str]] = ..., timeout_seconds: _Optional[int] = ..., status: _Optional[_Union[_status_pb2.ResourceStatus, _Mapping]] = ..., image_ref: _Optional[str] = ..., resolved_commit: _Optional[str] = ..., logs_ref: _Optional[str] = ..., start_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., completion_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., conditions: _Optional[_Iterable[_Union[BuildCondition, _Mapping]]] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class CreateSourceUploadRequest(_message.Message):
    __slots__ = ("project_id", "size_bytes", "sha256")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    SHA256_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    size_bytes: int
    sha256: str
    def __init__(self, project_id: _Optional[str] = ..., size_bytes: _Optional[int] = ..., sha256: _Optional[str] = ...) -> None: ...

class SourceUpload(_message.Message):
    __slots__ = ("tarball_object_ref", "upload_url", "expire_time")
    TARBALL_OBJECT_REF_FIELD_NUMBER: _ClassVar[int]
    UPLOAD_URL_FIELD_NUMBER: _ClassVar[int]
    EXPIRE_TIME_FIELD_NUMBER: _ClassVar[int]
    tarball_object_ref: str
    upload_url: str
    expire_time: _timestamp_pb2.Timestamp
    def __init__(self, tarball_object_ref: _Optional[str] = ..., upload_url: _Optional[str] = ..., expire_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class TriggerBuildRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "application_id", "destination_repository", "source", "builder", "timeout_seconds", "request_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ID_FIELD_NUMBER: _ClassVar[int]
    DESTINATION_REPOSITORY_FIELD_NUMBER: _ClassVar[int]
    SOURCE_FIELD_NUMBER: _ClassVar[int]
    BUILDER_FIELD_NUMBER: _ClassVar[int]
    TIMEOUT_SECONDS_FIELD_NUMBER: _ClassVar[int]
    REQUEST_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    application_id: str
    destination_repository: str
    source: BuildSource
    builder: Builder
    timeout_seconds: int
    request_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., application_id: _Optional[str] = ..., destination_repository: _Optional[str] = ..., source: _Optional[_Union[BuildSource, _Mapping]] = ..., builder: _Optional[_Union[Builder, str]] = ..., timeout_seconds: _Optional[int] = ..., request_id: _Optional[str] = ...) -> None: ...

class GetBuildRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "build_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    BUILD_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    build_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., build_id: _Optional[str] = ...) -> None: ...

class CancelBuildRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "build_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    BUILD_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    build_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., build_id: _Optional[str] = ...) -> None: ...

class GetBuildLogsRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "build_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    BUILD_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    build_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., build_id: _Optional[str] = ...) -> None: ...

class GetBuildLogsResponse(_message.Message):
    __slots__ = ("content",)
    CONTENT_FIELD_NUMBER: _ClassVar[int]
    content: str
    def __init__(self, content: _Optional[str] = ...) -> None: ...

class FollowBuildLogsRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "build_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    BUILD_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    build_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., build_id: _Optional[str] = ...) -> None: ...

class FollowBuildLogsResponse(_message.Message):
    __slots__ = ("content",)
    CONTENT_FIELD_NUMBER: _ClassVar[int]
    content: str
    def __init__(self, content: _Optional[str] = ...) -> None: ...

class ListBuildsRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "application_id", "page_size", "page_token")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ID_FIELD_NUMBER: _ClassVar[int]
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    application_id: str
    page_size: int
    page_token: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., application_id: _Optional[str] = ..., page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class ListBuildsResponse(_message.Message):
    __slots__ = ("builds", "next_page_token")
    BUILDS_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    builds: _containers.RepeatedCompositeFieldContainer[Build]
    next_page_token: str
    def __init__(self, builds: _Optional[_Iterable[_Union[Build, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...
