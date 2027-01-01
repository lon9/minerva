import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.common.v1 import status_pb2 as _status_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class FindWorkloadsUsingImageRequest(_message.Message):
    __slots__ = ("project_id", "repository", "digest")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    REPOSITORY_FIELD_NUMBER: _ClassVar[int]
    DIGEST_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    repository: str
    digest: str
    def __init__(self, project_id: _Optional[str] = ..., repository: _Optional[str] = ..., digest: _Optional[str] = ...) -> None: ...

class FindWorkloadsUsingImageResponse(_message.Message):
    __slots__ = ("users", "total")
    USERS_FIELD_NUMBER: _ClassVar[int]
    TOTAL_FIELD_NUMBER: _ClassVar[int]
    users: _containers.RepeatedCompositeFieldContainer[ImageUser]
    total: int
    def __init__(self, users: _Optional[_Iterable[_Union[ImageUser, _Mapping]]] = ..., total: _Optional[int] = ...) -> None: ...

class ImageUser(_message.Message):
    __slots__ = ("environment_id", "kind", "workload_id", "version_id", "phase")
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    WORKLOAD_ID_FIELD_NUMBER: _ClassVar[int]
    VERSION_ID_FIELD_NUMBER: _ClassVar[int]
    PHASE_FIELD_NUMBER: _ClassVar[int]
    environment_id: str
    kind: str
    workload_id: str
    version_id: str
    phase: str
    def __init__(self, environment_id: _Optional[str] = ..., kind: _Optional[str] = ..., workload_id: _Optional[str] = ..., version_id: _Optional[str] = ..., phase: _Optional[str] = ...) -> None: ...

class SetEnvironmentSuspendedRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "cluster_id", "suspended")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    SUSPENDED_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    cluster_id: str
    suspended: bool
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., cluster_id: _Optional[str] = ..., suspended: _Optional[bool] = ...) -> None: ...

class SetEnvironmentSuspendedResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class GetEnvironmentStatusRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "cluster_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    cluster_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., cluster_id: _Optional[str] = ...) -> None: ...

class GetEnvironmentStatusResponse(_message.Message):
    __slots__ = ("status",)
    STATUS_FIELD_NUMBER: _ClassVar[int]
    status: _status_pb2.ResourceStatus
    def __init__(self, status: _Optional[_Union[_status_pb2.ResourceStatus, _Mapping]] = ...) -> None: ...

class VerifyApplicationOwnershipRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "application_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    application_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., application_id: _Optional[str] = ...) -> None: ...

class VerifyApplicationOwnershipResponse(_message.Message):
    __slots__ = ("cluster_id",)
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    cluster_id: str
    def __init__(self, cluster_id: _Optional[str] = ...) -> None: ...

class VerifyJobOwnershipRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "job_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    JOB_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    job_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., job_id: _Optional[str] = ...) -> None: ...

class VerifyJobOwnershipResponse(_message.Message):
    __slots__ = ("cluster_id",)
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    cluster_id: str
    def __init__(self, cluster_id: _Optional[str] = ...) -> None: ...

class MintGitHubInstallationTokenRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "git_credential_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    GIT_CREDENTIAL_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    git_credential_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., git_credential_id: _Optional[str] = ...) -> None: ...

class MintGitHubInstallationTokenResponse(_message.Message):
    __slots__ = ("token", "expire_time")
    TOKEN_FIELD_NUMBER: _ClassVar[int]
    EXPIRE_TIME_FIELD_NUMBER: _ClassVar[int]
    token: str
    expire_time: _timestamp_pb2.Timestamp
    def __init__(self, token: _Optional[str] = ..., expire_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...
