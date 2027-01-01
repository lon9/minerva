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

class GitHubInstallationState(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    GIT_HUB_INSTALLATION_STATE_UNSPECIFIED: _ClassVar[GitHubInstallationState]
    GIT_HUB_INSTALLATION_STATE_ACTIVE: _ClassVar[GitHubInstallationState]
    GIT_HUB_INSTALLATION_STATE_SUSPENDED: _ClassVar[GitHubInstallationState]
    GIT_HUB_INSTALLATION_STATE_DELETED: _ClassVar[GitHubInstallationState]
GIT_HUB_INSTALLATION_STATE_UNSPECIFIED: GitHubInstallationState
GIT_HUB_INSTALLATION_STATE_ACTIVE: GitHubInstallationState
GIT_HUB_INSTALLATION_STATE_SUSPENDED: GitHubInstallationState
GIT_HUB_INSTALLATION_STATE_DELETED: GitHubInstallationState

class GitHubInstallation(_message.Message):
    __slots__ = ("github_installation_id", "project_id", "account_login", "account_type", "repository_selection", "state", "create_time")
    GITHUB_INSTALLATION_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ACCOUNT_LOGIN_FIELD_NUMBER: _ClassVar[int]
    ACCOUNT_TYPE_FIELD_NUMBER: _ClassVar[int]
    REPOSITORY_SELECTION_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    github_installation_id: int
    project_id: str
    account_login: str
    account_type: str
    repository_selection: str
    state: GitHubInstallationState
    create_time: _timestamp_pb2.Timestamp
    def __init__(self, github_installation_id: _Optional[int] = ..., project_id: _Optional[str] = ..., account_login: _Optional[str] = ..., account_type: _Optional[str] = ..., repository_selection: _Optional[str] = ..., state: _Optional[_Union[GitHubInstallationState, str]] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class GetGitHubInstallUrlRequest(_message.Message):
    __slots__ = ("project_id",)
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    def __init__(self, project_id: _Optional[str] = ...) -> None: ...

class GetGitHubInstallUrlResponse(_message.Message):
    __slots__ = ("install_url",)
    INSTALL_URL_FIELD_NUMBER: _ClassVar[int]
    install_url: str
    def __init__(self, install_url: _Optional[str] = ...) -> None: ...

class CompleteGitHubInstallationRequest(_message.Message):
    __slots__ = ("project_id", "github_installation_id", "code", "state")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    GITHUB_INSTALLATION_ID_FIELD_NUMBER: _ClassVar[int]
    CODE_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    github_installation_id: int
    code: str
    state: str
    def __init__(self, project_id: _Optional[str] = ..., github_installation_id: _Optional[int] = ..., code: _Optional[str] = ..., state: _Optional[str] = ...) -> None: ...

class ListGitHubInstallationsRequest(_message.Message):
    __slots__ = ("project_id",)
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    def __init__(self, project_id: _Optional[str] = ...) -> None: ...

class ListGitHubInstallationsResponse(_message.Message):
    __slots__ = ("installations",)
    INSTALLATIONS_FIELD_NUMBER: _ClassVar[int]
    installations: _containers.RepeatedCompositeFieldContainer[GitHubInstallation]
    def __init__(self, installations: _Optional[_Iterable[_Union[GitHubInstallation, _Mapping]]] = ...) -> None: ...

class DeleteGitHubInstallationRequest(_message.Message):
    __slots__ = ("project_id", "github_installation_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    GITHUB_INSTALLATION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    github_installation_id: int
    def __init__(self, project_id: _Optional[str] = ..., github_installation_id: _Optional[int] = ...) -> None: ...

class DeleteGitHubInstallationResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListGitHubRepositoriesRequest(_message.Message):
    __slots__ = ("project_id", "github_installation_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    GITHUB_INSTALLATION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    github_installation_id: int
    def __init__(self, project_id: _Optional[str] = ..., github_installation_id: _Optional[int] = ...) -> None: ...

class GitHubRepository(_message.Message):
    __slots__ = ("repository_id", "full_name", "private")
    REPOSITORY_ID_FIELD_NUMBER: _ClassVar[int]
    FULL_NAME_FIELD_NUMBER: _ClassVar[int]
    PRIVATE_FIELD_NUMBER: _ClassVar[int]
    repository_id: int
    full_name: str
    private: bool
    def __init__(self, repository_id: _Optional[int] = ..., full_name: _Optional[str] = ..., private: _Optional[bool] = ...) -> None: ...

class ListGitHubRepositoriesResponse(_message.Message):
    __slots__ = ("repositories",)
    REPOSITORIES_FIELD_NUMBER: _ClassVar[int]
    repositories: _containers.RepeatedCompositeFieldContainer[GitHubRepository]
    def __init__(self, repositories: _Optional[_Iterable[_Union[GitHubRepository, _Mapping]]] = ...) -> None: ...
