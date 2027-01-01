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

class RolloutType(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    ROLLOUT_TYPE_UNSPECIFIED: _ClassVar[RolloutType]
    ROLLOUT_TYPE_ROLLING_UPDATE: _ClassVar[RolloutType]
    ROLLOUT_TYPE_CANARY: _ClassVar[RolloutType]

class ProbeType(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PROBE_TYPE_UNSPECIFIED: _ClassVar[ProbeType]
    PROBE_TYPE_HTTP: _ClassVar[ProbeType]
    PROBE_TYPE_TCP: _ClassVar[ProbeType]
    PROBE_TYPE_EXEC: _ClassVar[ProbeType]
ROLLOUT_TYPE_UNSPECIFIED: RolloutType
ROLLOUT_TYPE_ROLLING_UPDATE: RolloutType
ROLLOUT_TYPE_CANARY: RolloutType
PROBE_TYPE_UNSPECIFIED: ProbeType
PROBE_TYPE_HTTP: ProbeType
PROBE_TYPE_TCP: ProbeType
PROBE_TYPE_EXEC: ProbeType

class Probe(_message.Message):
    __slots__ = ("type", "path", "command", "initial_delay_seconds", "period_seconds", "failure_threshold")
    TYPE_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    COMMAND_FIELD_NUMBER: _ClassVar[int]
    INITIAL_DELAY_SECONDS_FIELD_NUMBER: _ClassVar[int]
    PERIOD_SECONDS_FIELD_NUMBER: _ClassVar[int]
    FAILURE_THRESHOLD_FIELD_NUMBER: _ClassVar[int]
    type: ProbeType
    path: str
    command: _containers.RepeatedScalarFieldContainer[str]
    initial_delay_seconds: int
    period_seconds: int
    failure_threshold: int
    def __init__(self, type: _Optional[_Union[ProbeType, str]] = ..., path: _Optional[str] = ..., command: _Optional[_Iterable[str]] = ..., initial_delay_seconds: _Optional[int] = ..., period_seconds: _Optional[int] = ..., failure_threshold: _Optional[int] = ...) -> None: ...

class EnvVar(_message.Message):
    __slots__ = ("name", "value")
    NAME_FIELD_NUMBER: _ClassVar[int]
    VALUE_FIELD_NUMBER: _ClassVar[int]
    name: str
    value: str
    def __init__(self, name: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...

class Container(_message.Message):
    __slots__ = ("port", "command", "args", "env", "readiness_probe", "liveness_probe")
    PORT_FIELD_NUMBER: _ClassVar[int]
    COMMAND_FIELD_NUMBER: _ClassVar[int]
    ARGS_FIELD_NUMBER: _ClassVar[int]
    ENV_FIELD_NUMBER: _ClassVar[int]
    READINESS_PROBE_FIELD_NUMBER: _ClassVar[int]
    LIVENESS_PROBE_FIELD_NUMBER: _ClassVar[int]
    port: int
    command: _containers.RepeatedScalarFieldContainer[str]
    args: _containers.RepeatedScalarFieldContainer[str]
    env: _containers.RepeatedCompositeFieldContainer[EnvVar]
    readiness_probe: Probe
    liveness_probe: Probe
    def __init__(self, port: _Optional[int] = ..., command: _Optional[_Iterable[str]] = ..., args: _Optional[_Iterable[str]] = ..., env: _Optional[_Iterable[_Union[EnvVar, _Mapping]]] = ..., readiness_probe: _Optional[_Union[Probe, _Mapping]] = ..., liveness_probe: _Optional[_Union[Probe, _Mapping]] = ...) -> None: ...

class CanaryStep(_message.Message):
    __slots__ = ("weight",)
    WEIGHT_FIELD_NUMBER: _ClassVar[int]
    weight: int
    def __init__(self, weight: _Optional[int] = ...) -> None: ...

class RolloutAnalysis(_message.Message):
    __slots__ = ("enabled", "profile")
    ENABLED_FIELD_NUMBER: _ClassVar[int]
    PROFILE_FIELD_NUMBER: _ClassVar[int]
    enabled: bool
    profile: str
    def __init__(self, enabled: _Optional[bool] = ..., profile: _Optional[str] = ...) -> None: ...

class RolloutStrategy(_message.Message):
    __slots__ = ("type", "canary_steps", "analysis")
    TYPE_FIELD_NUMBER: _ClassVar[int]
    CANARY_STEPS_FIELD_NUMBER: _ClassVar[int]
    ANALYSIS_FIELD_NUMBER: _ClassVar[int]
    type: RolloutType
    canary_steps: _containers.RepeatedCompositeFieldContainer[CanaryStep]
    analysis: RolloutAnalysis
    def __init__(self, type: _Optional[_Union[RolloutType, str]] = ..., canary_steps: _Optional[_Iterable[_Union[CanaryStep, _Mapping]]] = ..., analysis: _Optional[_Union[RolloutAnalysis, _Mapping]] = ...) -> None: ...

class ReleaseCondition(_message.Message):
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

class Release(_message.Message):
    __slots__ = ("release_id", "project_id", "environment_id", "application_id", "build_id", "config_ref", "container", "rollout_strategy", "status", "traffic_percentage", "conditions", "create_time")
    RELEASE_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ID_FIELD_NUMBER: _ClassVar[int]
    BUILD_ID_FIELD_NUMBER: _ClassVar[int]
    CONFIG_REF_FIELD_NUMBER: _ClassVar[int]
    CONTAINER_FIELD_NUMBER: _ClassVar[int]
    ROLLOUT_STRATEGY_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    TRAFFIC_PERCENTAGE_FIELD_NUMBER: _ClassVar[int]
    CONDITIONS_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    release_id: str
    project_id: str
    environment_id: str
    application_id: str
    build_id: str
    config_ref: str
    container: Container
    rollout_strategy: RolloutStrategy
    status: _status_pb2.ResourceStatus
    traffic_percentage: int
    conditions: _containers.RepeatedCompositeFieldContainer[ReleaseCondition]
    create_time: _timestamp_pb2.Timestamp
    def __init__(self, release_id: _Optional[str] = ..., project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., application_id: _Optional[str] = ..., build_id: _Optional[str] = ..., config_ref: _Optional[str] = ..., container: _Optional[_Union[Container, _Mapping]] = ..., rollout_strategy: _Optional[_Union[RolloutStrategy, _Mapping]] = ..., status: _Optional[_Union[_status_pb2.ResourceStatus, _Mapping]] = ..., traffic_percentage: _Optional[int] = ..., conditions: _Optional[_Iterable[_Union[ReleaseCondition, _Mapping]]] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class CreateReleaseRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "application_id", "build_id", "config_ref", "container", "rollout_strategy", "request_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ID_FIELD_NUMBER: _ClassVar[int]
    BUILD_ID_FIELD_NUMBER: _ClassVar[int]
    CONFIG_REF_FIELD_NUMBER: _ClassVar[int]
    CONTAINER_FIELD_NUMBER: _ClassVar[int]
    ROLLOUT_STRATEGY_FIELD_NUMBER: _ClassVar[int]
    REQUEST_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    application_id: str
    build_id: str
    config_ref: str
    container: Container
    rollout_strategy: RolloutStrategy
    request_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., application_id: _Optional[str] = ..., build_id: _Optional[str] = ..., config_ref: _Optional[str] = ..., container: _Optional[_Union[Container, _Mapping]] = ..., rollout_strategy: _Optional[_Union[RolloutStrategy, _Mapping]] = ..., request_id: _Optional[str] = ...) -> None: ...

class GetReleaseRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "release_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    RELEASE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    release_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., release_id: _Optional[str] = ...) -> None: ...

class ListReleasesRequest(_message.Message):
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

class ListReleasesResponse(_message.Message):
    __slots__ = ("releases", "next_page_token")
    RELEASES_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    releases: _containers.RepeatedCompositeFieldContainer[Release]
    next_page_token: str
    def __init__(self, releases: _Optional[_Iterable[_Union[Release, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class PromoteReleaseRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "release_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    RELEASE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    release_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., release_id: _Optional[str] = ...) -> None: ...

class RollbackReleaseRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "release_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    RELEASE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    release_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., release_id: _Optional[str] = ...) -> None: ...
