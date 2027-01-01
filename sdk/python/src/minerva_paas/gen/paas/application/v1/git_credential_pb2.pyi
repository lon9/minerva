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

class GitCredentialType(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    GIT_CREDENTIAL_TYPE_UNSPECIFIED: _ClassVar[GitCredentialType]
    GIT_CREDENTIAL_TYPE_HTTPS_TOKEN: _ClassVar[GitCredentialType]
    GIT_CREDENTIAL_TYPE_SSH_KEY: _ClassVar[GitCredentialType]
    GIT_CREDENTIAL_TYPE_GITHUB_APP: _ClassVar[GitCredentialType]
GIT_CREDENTIAL_TYPE_UNSPECIFIED: GitCredentialType
GIT_CREDENTIAL_TYPE_HTTPS_TOKEN: GitCredentialType
GIT_CREDENTIAL_TYPE_SSH_KEY: GitCredentialType
GIT_CREDENTIAL_TYPE_GITHUB_APP: GitCredentialType

class GitCredential(_message.Message):
    __slots__ = ("git_credential_id", "project_id", "environment_id", "display_name", "type", "host", "create_time", "github_repository")
    GIT_CREDENTIAL_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DISPLAY_NAME_FIELD_NUMBER: _ClassVar[int]
    TYPE_FIELD_NUMBER: _ClassVar[int]
    HOST_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    GITHUB_REPOSITORY_FIELD_NUMBER: _ClassVar[int]
    git_credential_id: str
    project_id: str
    environment_id: str
    display_name: str
    type: GitCredentialType
    host: str
    create_time: _timestamp_pb2.Timestamp
    github_repository: GitHubRepositoryRef
    def __init__(self, git_credential_id: _Optional[str] = ..., project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., display_name: _Optional[str] = ..., type: _Optional[_Union[GitCredentialType, str]] = ..., host: _Optional[str] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., github_repository: _Optional[_Union[GitHubRepositoryRef, _Mapping]] = ...) -> None: ...

class GitHubRepositoryRef(_message.Message):
    __slots__ = ("github_installation_id", "repository_id", "repository_full_name")
    GITHUB_INSTALLATION_ID_FIELD_NUMBER: _ClassVar[int]
    REPOSITORY_ID_FIELD_NUMBER: _ClassVar[int]
    REPOSITORY_FULL_NAME_FIELD_NUMBER: _ClassVar[int]
    github_installation_id: int
    repository_id: int
    repository_full_name: str
    def __init__(self, github_installation_id: _Optional[int] = ..., repository_id: _Optional[int] = ..., repository_full_name: _Optional[str] = ...) -> None: ...

class GitCredentialSecret(_message.Message):
    __slots__ = ("username", "token", "ssh_private_key", "known_hosts")
    USERNAME_FIELD_NUMBER: _ClassVar[int]
    TOKEN_FIELD_NUMBER: _ClassVar[int]
    SSH_PRIVATE_KEY_FIELD_NUMBER: _ClassVar[int]
    KNOWN_HOSTS_FIELD_NUMBER: _ClassVar[int]
    username: str
    token: str
    ssh_private_key: str
    known_hosts: str
    def __init__(self, username: _Optional[str] = ..., token: _Optional[str] = ..., ssh_private_key: _Optional[str] = ..., known_hosts: _Optional[str] = ...) -> None: ...

class CreateGitCredentialRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "display_name", "type", "host", "secret", "github_repository")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DISPLAY_NAME_FIELD_NUMBER: _ClassVar[int]
    TYPE_FIELD_NUMBER: _ClassVar[int]
    HOST_FIELD_NUMBER: _ClassVar[int]
    SECRET_FIELD_NUMBER: _ClassVar[int]
    GITHUB_REPOSITORY_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    display_name: str
    type: GitCredentialType
    host: str
    secret: GitCredentialSecret
    github_repository: GitHubRepositoryRef
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., display_name: _Optional[str] = ..., type: _Optional[_Union[GitCredentialType, str]] = ..., host: _Optional[str] = ..., secret: _Optional[_Union[GitCredentialSecret, _Mapping]] = ..., github_repository: _Optional[_Union[GitHubRepositoryRef, _Mapping]] = ...) -> None: ...

class GetGitCredentialRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "git_credential_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    GIT_CREDENTIAL_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    git_credential_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., git_credential_id: _Optional[str] = ...) -> None: ...

class ListGitCredentialsRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "page_size", "page_token")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    page_size: int
    page_token: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class ListGitCredentialsResponse(_message.Message):
    __slots__ = ("git_credentials", "next_page_token")
    GIT_CREDENTIALS_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    git_credentials: _containers.RepeatedCompositeFieldContainer[GitCredential]
    next_page_token: str
    def __init__(self, git_credentials: _Optional[_Iterable[_Union[GitCredential, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class DeleteGitCredentialRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "git_credential_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    GIT_CREDENTIAL_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    git_credential_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., git_credential_id: _Optional[str] = ...) -> None: ...

class DeleteGitCredentialResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...
