import datetime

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

class WorkspacePlan(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    WORKSPACE_PLAN_UNSPECIFIED: _ClassVar[WorkspacePlan]
    WORKSPACE_PLAN_SMALL: _ClassVar[WorkspacePlan]
    WORKSPACE_PLAN_MEDIUM: _ClassVar[WorkspacePlan]
    WORKSPACE_PLAN_LARGE: _ClassVar[WorkspacePlan]

class WorkspaceNetwork(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    WORKSPACE_NETWORK_UNSPECIFIED: _ClassVar[WorkspaceNetwork]
    WORKSPACE_NETWORK_NONE: _ClassVar[WorkspaceNetwork]
    WORKSPACE_NETWORK_INTERNET: _ClassVar[WorkspaceNetwork]
WORKSPACE_PLAN_UNSPECIFIED: WorkspacePlan
WORKSPACE_PLAN_SMALL: WorkspacePlan
WORKSPACE_PLAN_MEDIUM: WorkspacePlan
WORKSPACE_PLAN_LARGE: WorkspacePlan
WORKSPACE_NETWORK_UNSPECIFIED: WorkspaceNetwork
WORKSPACE_NETWORK_NONE: WorkspaceNetwork
WORKSPACE_NETWORK_INTERNET: WorkspaceNetwork

class Workspace(_message.Message):
    __slots__ = ("workspace_id", "project_id", "environment_id", "name", "display_name", "image", "plan", "network", "status", "expire_time", "create_time", "volumes", "application_access")
    WORKSPACE_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    DISPLAY_NAME_FIELD_NUMBER: _ClassVar[int]
    IMAGE_FIELD_NUMBER: _ClassVar[int]
    PLAN_FIELD_NUMBER: _ClassVar[int]
    NETWORK_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    EXPIRE_TIME_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    VOLUMES_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ACCESS_FIELD_NUMBER: _ClassVar[int]
    workspace_id: str
    project_id: str
    environment_id: str
    name: str
    display_name: str
    image: str
    plan: WorkspacePlan
    network: WorkspaceNetwork
    status: _status_pb2.ResourceStatus
    expire_time: _timestamp_pb2.Timestamp
    create_time: _timestamp_pb2.Timestamp
    volumes: _containers.RepeatedCompositeFieldContainer[WorkspaceVolume]
    application_access: _containers.RepeatedCompositeFieldContainer[WorkspaceApplicationAccess]
    def __init__(self, workspace_id: _Optional[str] = ..., project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., name: _Optional[str] = ..., display_name: _Optional[str] = ..., image: _Optional[str] = ..., plan: _Optional[_Union[WorkspacePlan, str]] = ..., network: _Optional[_Union[WorkspaceNetwork, str]] = ..., status: _Optional[_Union[_status_pb2.ResourceStatus, _Mapping]] = ..., expire_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., volumes: _Optional[_Iterable[_Union[WorkspaceVolume, _Mapping]]] = ..., application_access: _Optional[_Iterable[_Union[WorkspaceApplicationAccess, _Mapping]]] = ...) -> None: ...

class WorkspaceApplicationAccess(_message.Message):
    __slots__ = ("application", "ports")
    APPLICATION_FIELD_NUMBER: _ClassVar[int]
    PORTS_FIELD_NUMBER: _ClassVar[int]
    application: str
    ports: _containers.RepeatedScalarFieldContainer[int]
    def __init__(self, application: _Optional[str] = ..., ports: _Optional[_Iterable[int]] = ...) -> None: ...

class WorkspaceVolume(_message.Message):
    __slots__ = ("volume_id", "mount_path", "shared_mount_path")
    VOLUME_ID_FIELD_NUMBER: _ClassVar[int]
    MOUNT_PATH_FIELD_NUMBER: _ClassVar[int]
    SHARED_MOUNT_PATH_FIELD_NUMBER: _ClassVar[int]
    volume_id: str
    mount_path: str
    shared_mount_path: str
    def __init__(self, volume_id: _Optional[str] = ..., mount_path: _Optional[str] = ..., shared_mount_path: _Optional[str] = ...) -> None: ...

class CreateWorkspaceRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "name", "display_name", "image", "plan", "network", "ttl_seconds", "volumes", "application_access", "task_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    DISPLAY_NAME_FIELD_NUMBER: _ClassVar[int]
    IMAGE_FIELD_NUMBER: _ClassVar[int]
    PLAN_FIELD_NUMBER: _ClassVar[int]
    NETWORK_FIELD_NUMBER: _ClassVar[int]
    TTL_SECONDS_FIELD_NUMBER: _ClassVar[int]
    VOLUMES_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ACCESS_FIELD_NUMBER: _ClassVar[int]
    TASK_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    name: str
    display_name: str
    image: str
    plan: WorkspacePlan
    network: WorkspaceNetwork
    ttl_seconds: int
    volumes: _containers.RepeatedCompositeFieldContainer[WorkspaceVolume]
    application_access: _containers.RepeatedCompositeFieldContainer[WorkspaceApplicationAccess]
    task_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., name: _Optional[str] = ..., display_name: _Optional[str] = ..., image: _Optional[str] = ..., plan: _Optional[_Union[WorkspacePlan, str]] = ..., network: _Optional[_Union[WorkspaceNetwork, str]] = ..., ttl_seconds: _Optional[int] = ..., volumes: _Optional[_Iterable[_Union[WorkspaceVolume, _Mapping]]] = ..., application_access: _Optional[_Iterable[_Union[WorkspaceApplicationAccess, _Mapping]]] = ..., task_id: _Optional[str] = ...) -> None: ...

class GetWorkspaceRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "workspace_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    WORKSPACE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    workspace_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., workspace_id: _Optional[str] = ...) -> None: ...

class ListWorkspacesRequest(_message.Message):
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

class ListWorkspacesResponse(_message.Message):
    __slots__ = ("workspaces", "next_page_token")
    WORKSPACES_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    workspaces: _containers.RepeatedCompositeFieldContainer[Workspace]
    next_page_token: str
    def __init__(self, workspaces: _Optional[_Iterable[_Union[Workspace, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class ListWorkspaceImagesRequest(_message.Message):
    __slots__ = ("project_id",)
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    def __init__(self, project_id: _Optional[str] = ...) -> None: ...

class ListWorkspaceImagesResponse(_message.Message):
    __slots__ = ("images", "project_image_prefix")
    IMAGES_FIELD_NUMBER: _ClassVar[int]
    PROJECT_IMAGE_PREFIX_FIELD_NUMBER: _ClassVar[int]
    images: _containers.RepeatedScalarFieldContainer[str]
    project_image_prefix: str
    def __init__(self, images: _Optional[_Iterable[str]] = ..., project_image_prefix: _Optional[str] = ...) -> None: ...

class DeleteWorkspaceRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "workspace_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    WORKSPACE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    workspace_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., workspace_id: _Optional[str] = ...) -> None: ...

class DeleteWorkspaceResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ExecCommandRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "workspace_id", "command", "timeout_seconds")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    WORKSPACE_ID_FIELD_NUMBER: _ClassVar[int]
    COMMAND_FIELD_NUMBER: _ClassVar[int]
    TIMEOUT_SECONDS_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    workspace_id: str
    command: _containers.RepeatedScalarFieldContainer[str]
    timeout_seconds: int
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., workspace_id: _Optional[str] = ..., command: _Optional[_Iterable[str]] = ..., timeout_seconds: _Optional[int] = ...) -> None: ...

class ExecCommandResponse(_message.Message):
    __slots__ = ("exit_code", "stdout", "stderr", "stdout_truncated", "stderr_truncated", "timed_out")
    EXIT_CODE_FIELD_NUMBER: _ClassVar[int]
    STDOUT_FIELD_NUMBER: _ClassVar[int]
    STDERR_FIELD_NUMBER: _ClassVar[int]
    STDOUT_TRUNCATED_FIELD_NUMBER: _ClassVar[int]
    STDERR_TRUNCATED_FIELD_NUMBER: _ClassVar[int]
    TIMED_OUT_FIELD_NUMBER: _ClassVar[int]
    exit_code: int
    stdout: str
    stderr: str
    stdout_truncated: bool
    stderr_truncated: bool
    timed_out: bool
    def __init__(self, exit_code: _Optional[int] = ..., stdout: _Optional[str] = ..., stderr: _Optional[str] = ..., stdout_truncated: _Optional[bool] = ..., stderr_truncated: _Optional[bool] = ..., timed_out: _Optional[bool] = ...) -> None: ...

class StartExecRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "workspace_id", "command", "timeout_seconds")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    WORKSPACE_ID_FIELD_NUMBER: _ClassVar[int]
    COMMAND_FIELD_NUMBER: _ClassVar[int]
    TIMEOUT_SECONDS_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    workspace_id: str
    command: _containers.RepeatedScalarFieldContainer[str]
    timeout_seconds: int
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., workspace_id: _Optional[str] = ..., command: _Optional[_Iterable[str]] = ..., timeout_seconds: _Optional[int] = ...) -> None: ...

class StartExecResponse(_message.Message):
    __slots__ = ("exec_id",)
    EXEC_ID_FIELD_NUMBER: _ClassVar[int]
    exec_id: str
    def __init__(self, exec_id: _Optional[str] = ...) -> None: ...

class GetExecRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "workspace_id", "exec_id", "stdout_offset", "stderr_offset", "wait_seconds")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    WORKSPACE_ID_FIELD_NUMBER: _ClassVar[int]
    EXEC_ID_FIELD_NUMBER: _ClassVar[int]
    STDOUT_OFFSET_FIELD_NUMBER: _ClassVar[int]
    STDERR_OFFSET_FIELD_NUMBER: _ClassVar[int]
    WAIT_SECONDS_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    workspace_id: str
    exec_id: str
    stdout_offset: int
    stderr_offset: int
    wait_seconds: int
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., workspace_id: _Optional[str] = ..., exec_id: _Optional[str] = ..., stdout_offset: _Optional[int] = ..., stderr_offset: _Optional[int] = ..., wait_seconds: _Optional[int] = ...) -> None: ...

class GetExecResponse(_message.Message):
    __slots__ = ("status", "exit_code", "stdout", "stderr", "stdout_next_offset", "stderr_next_offset", "more_output")
    STATUS_FIELD_NUMBER: _ClassVar[int]
    EXIT_CODE_FIELD_NUMBER: _ClassVar[int]
    STDOUT_FIELD_NUMBER: _ClassVar[int]
    STDERR_FIELD_NUMBER: _ClassVar[int]
    STDOUT_NEXT_OFFSET_FIELD_NUMBER: _ClassVar[int]
    STDERR_NEXT_OFFSET_FIELD_NUMBER: _ClassVar[int]
    MORE_OUTPUT_FIELD_NUMBER: _ClassVar[int]
    status: _status_pb2.ResourceStatus
    exit_code: int
    stdout: str
    stderr: str
    stdout_next_offset: int
    stderr_next_offset: int
    more_output: bool
    def __init__(self, status: _Optional[_Union[_status_pb2.ResourceStatus, _Mapping]] = ..., exit_code: _Optional[int] = ..., stdout: _Optional[str] = ..., stderr: _Optional[str] = ..., stdout_next_offset: _Optional[int] = ..., stderr_next_offset: _Optional[int] = ..., more_output: _Optional[bool] = ...) -> None: ...

class WriteFileRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "workspace_id", "path", "text", "data")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    WORKSPACE_ID_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    TEXT_FIELD_NUMBER: _ClassVar[int]
    DATA_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    workspace_id: str
    path: str
    text: str
    data: bytes
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., workspace_id: _Optional[str] = ..., path: _Optional[str] = ..., text: _Optional[str] = ..., data: _Optional[bytes] = ...) -> None: ...

class WriteFileResponse(_message.Message):
    __slots__ = ("path", "size_bytes", "sha256")
    PATH_FIELD_NUMBER: _ClassVar[int]
    SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    SHA256_FIELD_NUMBER: _ClassVar[int]
    path: str
    size_bytes: int
    sha256: str
    def __init__(self, path: _Optional[str] = ..., size_bytes: _Optional[int] = ..., sha256: _Optional[str] = ...) -> None: ...

class ReadFileRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "workspace_id", "path")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    WORKSPACE_ID_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    workspace_id: str
    path: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., workspace_id: _Optional[str] = ..., path: _Optional[str] = ...) -> None: ...

class ReadFileResponse(_message.Message):
    __slots__ = ("text", "data", "size_bytes", "sha256")
    TEXT_FIELD_NUMBER: _ClassVar[int]
    DATA_FIELD_NUMBER: _ClassVar[int]
    SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    SHA256_FIELD_NUMBER: _ClassVar[int]
    text: str
    data: bytes
    size_bytes: int
    sha256: str
    def __init__(self, text: _Optional[str] = ..., data: _Optional[bytes] = ..., size_bytes: _Optional[int] = ..., sha256: _Optional[str] = ...) -> None: ...
