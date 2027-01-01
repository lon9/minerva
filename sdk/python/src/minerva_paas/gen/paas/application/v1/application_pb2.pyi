import datetime

from google.protobuf import field_mask_pb2 as _field_mask_pb2
from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.common.v1 import status_pb2 as _status_pb2
from minerva_paas.gen.paas.api.v1 import options_pb2 as _options_pb2
from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from minerva_paas.gen.paas.application.v1 import volume_pb2 as _volume_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class ScalingMetric(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    SCALING_METRIC_UNSPECIFIED: _ClassVar[ScalingMetric]
    SCALING_METRIC_CPU: _ClassVar[ScalingMetric]
    SCALING_METRIC_MEMORY: _ClassVar[ScalingMetric]

class ApplicationKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    APPLICATION_KIND_UNSPECIFIED: _ClassVar[ApplicationKind]
    APPLICATION_KIND_WEB: _ClassVar[ApplicationKind]
    APPLICATION_KIND_WORKER: _ClassVar[ApplicationKind]

class ApplicationAuth(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    APPLICATION_AUTH_UNSPECIFIED: _ClassVar[ApplicationAuth]
    APPLICATION_AUTH_IAM: _ClassVar[ApplicationAuth]
    APPLICATION_AUTH_PUBLIC: _ClassVar[ApplicationAuth]
SCALING_METRIC_UNSPECIFIED: ScalingMetric
SCALING_METRIC_CPU: ScalingMetric
SCALING_METRIC_MEMORY: ScalingMetric
APPLICATION_KIND_UNSPECIFIED: ApplicationKind
APPLICATION_KIND_WEB: ApplicationKind
APPLICATION_KIND_WORKER: ApplicationKind
APPLICATION_AUTH_UNSPECIFIED: ApplicationAuth
APPLICATION_AUTH_IAM: ApplicationAuth
APPLICATION_AUTH_PUBLIC: ApplicationAuth

class ScalingPolicy(_message.Message):
    __slots__ = ("min_replicas", "max_replicas", "metric", "target_utilization")
    MIN_REPLICAS_FIELD_NUMBER: _ClassVar[int]
    MAX_REPLICAS_FIELD_NUMBER: _ClassVar[int]
    METRIC_FIELD_NUMBER: _ClassVar[int]
    TARGET_UTILIZATION_FIELD_NUMBER: _ClassVar[int]
    min_replicas: int
    max_replicas: int
    metric: ScalingMetric
    target_utilization: int
    def __init__(self, min_replicas: _Optional[int] = ..., max_replicas: _Optional[int] = ..., metric: _Optional[_Union[ScalingMetric, str]] = ..., target_utilization: _Optional[int] = ...) -> None: ...

class ResourceQuantities(_message.Message):
    __slots__ = ("cpu", "memory")
    CPU_FIELD_NUMBER: _ClassVar[int]
    MEMORY_FIELD_NUMBER: _ClassVar[int]
    cpu: str
    memory: str
    def __init__(self, cpu: _Optional[str] = ..., memory: _Optional[str] = ...) -> None: ...

class ResourceRequirements(_message.Message):
    __slots__ = ("requests", "limits")
    REQUESTS_FIELD_NUMBER: _ClassVar[int]
    LIMITS_FIELD_NUMBER: _ClassVar[int]
    requests: ResourceQuantities
    limits: ResourceQuantities
    def __init__(self, requests: _Optional[_Union[ResourceQuantities, _Mapping]] = ..., limits: _Optional[_Union[ResourceQuantities, _Mapping]] = ...) -> None: ...

class ApplicationCondition(_message.Message):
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

class Application(_message.Message):
    __slots__ = ("application_id", "project_id", "environment_id", "display_name", "scaling", "resources", "active_release_ref", "current_release_ref", "ready_replicas", "conditions", "create_time", "suspended", "name", "hostname", "kind", "auto_build", "access_auth", "etag", "status", "labels", "volumes")
    class LabelsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    APPLICATION_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DISPLAY_NAME_FIELD_NUMBER: _ClassVar[int]
    SCALING_FIELD_NUMBER: _ClassVar[int]
    RESOURCES_FIELD_NUMBER: _ClassVar[int]
    ACTIVE_RELEASE_REF_FIELD_NUMBER: _ClassVar[int]
    CURRENT_RELEASE_REF_FIELD_NUMBER: _ClassVar[int]
    READY_REPLICAS_FIELD_NUMBER: _ClassVar[int]
    CONDITIONS_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    SUSPENDED_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    HOSTNAME_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    AUTO_BUILD_FIELD_NUMBER: _ClassVar[int]
    ACCESS_AUTH_FIELD_NUMBER: _ClassVar[int]
    ETAG_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    LABELS_FIELD_NUMBER: _ClassVar[int]
    VOLUMES_FIELD_NUMBER: _ClassVar[int]
    application_id: str
    project_id: str
    environment_id: str
    display_name: str
    scaling: ScalingPolicy
    resources: ResourceRequirements
    active_release_ref: str
    current_release_ref: str
    ready_replicas: int
    conditions: _containers.RepeatedCompositeFieldContainer[ApplicationCondition]
    create_time: _timestamp_pb2.Timestamp
    suspended: bool
    name: str
    hostname: str
    kind: ApplicationKind
    auto_build: AutoBuildSettings
    access_auth: ApplicationAuth
    etag: str
    status: _status_pb2.ResourceStatus
    labels: _containers.ScalarMap[str, str]
    volumes: _containers.RepeatedCompositeFieldContainer[_volume_pb2.VolumeMount]
    def __init__(self, application_id: _Optional[str] = ..., project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., display_name: _Optional[str] = ..., scaling: _Optional[_Union[ScalingPolicy, _Mapping]] = ..., resources: _Optional[_Union[ResourceRequirements, _Mapping]] = ..., active_release_ref: _Optional[str] = ..., current_release_ref: _Optional[str] = ..., ready_replicas: _Optional[int] = ..., conditions: _Optional[_Iterable[_Union[ApplicationCondition, _Mapping]]] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., suspended: _Optional[bool] = ..., name: _Optional[str] = ..., hostname: _Optional[str] = ..., kind: _Optional[_Union[ApplicationKind, str]] = ..., auto_build: _Optional[_Union[AutoBuildSettings, _Mapping]] = ..., access_auth: _Optional[_Union[ApplicationAuth, str]] = ..., etag: _Optional[str] = ..., status: _Optional[_Union[_status_pb2.ResourceStatus, _Mapping]] = ..., labels: _Optional[_Mapping[str, str]] = ..., volumes: _Optional[_Iterable[_Union[_volume_pb2.VolumeMount, _Mapping]]] = ...) -> None: ...

class AutoBuildSettings(_message.Message):
    __slots__ = ("enabled", "url", "builder", "branch", "credential_ref", "context_dir", "dockerfile_path")
    ENABLED_FIELD_NUMBER: _ClassVar[int]
    URL_FIELD_NUMBER: _ClassVar[int]
    BUILDER_FIELD_NUMBER: _ClassVar[int]
    BRANCH_FIELD_NUMBER: _ClassVar[int]
    CREDENTIAL_REF_FIELD_NUMBER: _ClassVar[int]
    CONTEXT_DIR_FIELD_NUMBER: _ClassVar[int]
    DOCKERFILE_PATH_FIELD_NUMBER: _ClassVar[int]
    enabled: bool
    url: str
    builder: str
    branch: str
    credential_ref: str
    context_dir: str
    dockerfile_path: str
    def __init__(self, enabled: _Optional[bool] = ..., url: _Optional[str] = ..., builder: _Optional[str] = ..., branch: _Optional[str] = ..., credential_ref: _Optional[str] = ..., context_dir: _Optional[str] = ..., dockerfile_path: _Optional[str] = ...) -> None: ...

class CreateApplicationRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "display_name", "scaling", "resources", "name", "kind", "access_auth", "request_id", "labels", "volumes")
    class LabelsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DISPLAY_NAME_FIELD_NUMBER: _ClassVar[int]
    SCALING_FIELD_NUMBER: _ClassVar[int]
    RESOURCES_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    ACCESS_AUTH_FIELD_NUMBER: _ClassVar[int]
    REQUEST_ID_FIELD_NUMBER: _ClassVar[int]
    LABELS_FIELD_NUMBER: _ClassVar[int]
    VOLUMES_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    display_name: str
    scaling: ScalingPolicy
    resources: ResourceRequirements
    name: str
    kind: ApplicationKind
    access_auth: ApplicationAuth
    request_id: str
    labels: _containers.ScalarMap[str, str]
    volumes: _containers.RepeatedCompositeFieldContainer[_volume_pb2.VolumeMount]
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., display_name: _Optional[str] = ..., scaling: _Optional[_Union[ScalingPolicy, _Mapping]] = ..., resources: _Optional[_Union[ResourceRequirements, _Mapping]] = ..., name: _Optional[str] = ..., kind: _Optional[_Union[ApplicationKind, str]] = ..., access_auth: _Optional[_Union[ApplicationAuth, str]] = ..., request_id: _Optional[str] = ..., labels: _Optional[_Mapping[str, str]] = ..., volumes: _Optional[_Iterable[_Union[_volume_pb2.VolumeMount, _Mapping]]] = ...) -> None: ...

class GetApplicationRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "application_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    application_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., application_id: _Optional[str] = ...) -> None: ...

class ListApplicationsRequest(_message.Message):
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

class ListApplicationsResponse(_message.Message):
    __slots__ = ("applications", "next_page_token")
    APPLICATIONS_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    applications: _containers.RepeatedCompositeFieldContainer[Application]
    next_page_token: str
    def __init__(self, applications: _Optional[_Iterable[_Union[Application, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class UpdateApplicationRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "application_id", "resource", "update_mask")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ID_FIELD_NUMBER: _ClassVar[int]
    RESOURCE_FIELD_NUMBER: _ClassVar[int]
    UPDATE_MASK_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    application_id: str
    resource: Application
    update_mask: _field_mask_pb2.FieldMask
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., application_id: _Optional[str] = ..., resource: _Optional[_Union[Application, _Mapping]] = ..., update_mask: _Optional[_Union[_field_mask_pb2.FieldMask, _Mapping]] = ...) -> None: ...

class RotateWebhookSecretRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "application_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    application_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., application_id: _Optional[str] = ...) -> None: ...

class RotateWebhookSecretResponse(_message.Message):
    __slots__ = ("secret", "webhook_path")
    SECRET_FIELD_NUMBER: _ClassVar[int]
    WEBHOOK_PATH_FIELD_NUMBER: _ClassVar[int]
    secret: str
    webhook_path: str
    def __init__(self, secret: _Optional[str] = ..., webhook_path: _Optional[str] = ...) -> None: ...

class SetAutoActivateRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "auto_activate")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    AUTO_ACTIVATE_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    auto_activate: bool
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., auto_activate: _Optional[bool] = ...) -> None: ...

class SetAutoActivateResponse(_message.Message):
    __slots__ = ("auto_activate",)
    AUTO_ACTIVATE_FIELD_NUMBER: _ClassVar[int]
    auto_activate: bool
    def __init__(self, auto_activate: _Optional[bool] = ...) -> None: ...

class GetAutoActivateRequest(_message.Message):
    __slots__ = ("project_id", "environment_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ...) -> None: ...

class GetAutoActivateResponse(_message.Message):
    __slots__ = ("auto_activate",)
    AUTO_ACTIVATE_FIELD_NUMBER: _ClassVar[int]
    auto_activate: bool
    def __init__(self, auto_activate: _Optional[bool] = ...) -> None: ...

class SuspendApplicationRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "application_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    application_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., application_id: _Optional[str] = ...) -> None: ...

class ResumeApplicationRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "application_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    application_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., application_id: _Optional[str] = ...) -> None: ...

class DeleteApplicationRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "application_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    APPLICATION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    application_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., application_id: _Optional[str] = ...) -> None: ...

class DeleteApplicationResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...
