import datetime

from google.protobuf import field_mask_pb2 as _field_mask_pb2
from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.common.v1 import status_pb2 as _status_pb2
from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from minerva_paas.gen.paas.project.v1 import project_pb2 as _project_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class ProjectDeletionTaskState(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PROJECT_DELETION_TASK_STATE_UNSPECIFIED: _ClassVar[ProjectDeletionTaskState]
    PROJECT_DELETION_TASK_STATE_PENDING: _ClassVar[ProjectDeletionTaskState]
    PROJECT_DELETION_TASK_STATE_IN_PROGRESS: _ClassVar[ProjectDeletionTaskState]
    PROJECT_DELETION_TASK_STATE_DONE: _ClassVar[ProjectDeletionTaskState]
    PROJECT_DELETION_TASK_STATE_FAILED: _ClassVar[ProjectDeletionTaskState]
    PROJECT_DELETION_TASK_STATE_SKIPPED: _ClassVar[ProjectDeletionTaskState]

class ProjectDeletionEdgeKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PROJECT_DELETION_EDGE_KIND_UNSPECIFIED: _ClassVar[ProjectDeletionEdgeKind]
    PROJECT_DELETION_EDGE_KIND_HARD: _ClassVar[ProjectDeletionEdgeKind]
    PROJECT_DELETION_EDGE_KIND_SOFT: _ClassVar[ProjectDeletionEdgeKind]
    PROJECT_DELETION_EDGE_KIND_CLEANUP: _ClassVar[ProjectDeletionEdgeKind]
PROJECT_DELETION_TASK_STATE_UNSPECIFIED: ProjectDeletionTaskState
PROJECT_DELETION_TASK_STATE_PENDING: ProjectDeletionTaskState
PROJECT_DELETION_TASK_STATE_IN_PROGRESS: ProjectDeletionTaskState
PROJECT_DELETION_TASK_STATE_DONE: ProjectDeletionTaskState
PROJECT_DELETION_TASK_STATE_FAILED: ProjectDeletionTaskState
PROJECT_DELETION_TASK_STATE_SKIPPED: ProjectDeletionTaskState
PROJECT_DELETION_EDGE_KIND_UNSPECIFIED: ProjectDeletionEdgeKind
PROJECT_DELETION_EDGE_KIND_HARD: ProjectDeletionEdgeKind
PROJECT_DELETION_EDGE_KIND_SOFT: ProjectDeletionEdgeKind
PROJECT_DELETION_EDGE_KIND_CLEANUP: ProjectDeletionEdgeKind

class ReconcileQuotaRequest(_message.Message):
    __slots__ = ("kind", "counts")
    KIND_FIELD_NUMBER: _ClassVar[int]
    COUNTS_FIELD_NUMBER: _ClassVar[int]
    kind: str
    counts: _containers.RepeatedCompositeFieldContainer[ProjectQuotaCount]
    def __init__(self, kind: _Optional[str] = ..., counts: _Optional[_Iterable[_Union[ProjectQuotaCount, _Mapping]]] = ...) -> None: ...

class ProjectQuotaCount(_message.Message):
    __slots__ = ("project_id", "count")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    COUNT_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    count: int
    def __init__(self, project_id: _Optional[str] = ..., count: _Optional[int] = ...) -> None: ...

class ReconcileQuotaResponse(_message.Message):
    __slots__ = ("drifted", "corrected")
    DRIFTED_FIELD_NUMBER: _ClassVar[int]
    CORRECTED_FIELD_NUMBER: _ClassVar[int]
    drifted: int
    corrected: int
    def __init__(self, drifted: _Optional[int] = ..., corrected: _Optional[int] = ...) -> None: ...

class ReserveQuotaRequest(_message.Message):
    __slots__ = ("project_id", "kind", "delta")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    DELTA_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    kind: str
    delta: int
    def __init__(self, project_id: _Optional[str] = ..., kind: _Optional[str] = ..., delta: _Optional[int] = ...) -> None: ...

class ReserveQuotaResponse(_message.Message):
    __slots__ = ("reserved",)
    RESERVED_FIELD_NUMBER: _ClassVar[int]
    reserved: int
    def __init__(self, reserved: _Optional[int] = ...) -> None: ...

class ListFiringAlertsRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListFiringAlertsResponse(_message.Message):
    __slots__ = ("alerts",)
    ALERTS_FIELD_NUMBER: _ClassVar[int]
    alerts: _containers.RepeatedCompositeFieldContainer[FiringAlert]
    def __init__(self, alerts: _Optional[_Iterable[_Union[FiringAlert, _Mapping]]] = ...) -> None: ...

class FiringAlert(_message.Message):
    __slots__ = ("name", "severity", "summary", "start_time")
    NAME_FIELD_NUMBER: _ClassVar[int]
    SEVERITY_FIELD_NUMBER: _ClassVar[int]
    SUMMARY_FIELD_NUMBER: _ClassVar[int]
    START_TIME_FIELD_NUMBER: _ClassVar[int]
    name: str
    severity: str
    summary: str
    start_time: _timestamp_pb2.Timestamp
    def __init__(self, name: _Optional[str] = ..., severity: _Optional[str] = ..., summary: _Optional[str] = ..., start_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class ListClustersRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListClustersResponse(_message.Message):
    __slots__ = ("clusters",)
    CLUSTERS_FIELD_NUMBER: _ClassVar[int]
    clusters: _containers.RepeatedCompositeFieldContainer[ClusterInfo]
    def __init__(self, clusters: _Optional[_Iterable[_Union[ClusterInfo, _Mapping]]] = ...) -> None: ...

class ClusterInfo(_message.Message):
    __slots__ = ("cluster_id", "api_server_url", "oidc_issuer", "jwks_url", "state", "capacity_units", "reserved_units", "arch", "placement_units", "reserved_functions", "function_placement", "function_capacity", "verified", "verify_time", "connection_fingerprint")
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    API_SERVER_URL_FIELD_NUMBER: _ClassVar[int]
    OIDC_ISSUER_FIELD_NUMBER: _ClassVar[int]
    JWKS_URL_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    CAPACITY_UNITS_FIELD_NUMBER: _ClassVar[int]
    RESERVED_UNITS_FIELD_NUMBER: _ClassVar[int]
    ARCH_FIELD_NUMBER: _ClassVar[int]
    PLACEMENT_UNITS_FIELD_NUMBER: _ClassVar[int]
    RESERVED_FUNCTIONS_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_PLACEMENT_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_CAPACITY_FIELD_NUMBER: _ClassVar[int]
    VERIFIED_FIELD_NUMBER: _ClassVar[int]
    VERIFY_TIME_FIELD_NUMBER: _ClassVar[int]
    CONNECTION_FINGERPRINT_FIELD_NUMBER: _ClassVar[int]
    cluster_id: str
    api_server_url: str
    oidc_issuer: str
    jwks_url: str
    state: str
    capacity_units: int
    reserved_units: int
    arch: str
    placement_units: int
    reserved_functions: int
    function_placement: int
    function_capacity: int
    verified: bool
    verify_time: _timestamp_pb2.Timestamp
    connection_fingerprint: str
    def __init__(self, cluster_id: _Optional[str] = ..., api_server_url: _Optional[str] = ..., oidc_issuer: _Optional[str] = ..., jwks_url: _Optional[str] = ..., state: _Optional[str] = ..., capacity_units: _Optional[int] = ..., reserved_units: _Optional[int] = ..., arch: _Optional[str] = ..., placement_units: _Optional[int] = ..., reserved_functions: _Optional[int] = ..., function_placement: _Optional[int] = ..., function_capacity: _Optional[int] = ..., verified: _Optional[bool] = ..., verify_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., connection_fingerprint: _Optional[str] = ...) -> None: ...

class SetClusterStateRequest(_message.Message):
    __slots__ = ("cluster_id", "state")
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    cluster_id: str
    state: str
    def __init__(self, cluster_id: _Optional[str] = ..., state: _Optional[str] = ...) -> None: ...

class SetClusterStateResponse(_message.Message):
    __slots__ = ("cluster",)
    CLUSTER_FIELD_NUMBER: _ClassVar[int]
    cluster: ClusterInfo
    def __init__(self, cluster: _Optional[_Union[ClusterInfo, _Mapping]] = ...) -> None: ...

class UpdateClusterLimitsRequest(_message.Message):
    __slots__ = ("cluster_id", "resource", "update_mask")
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    RESOURCE_FIELD_NUMBER: _ClassVar[int]
    UPDATE_MASK_FIELD_NUMBER: _ClassVar[int]
    cluster_id: str
    resource: ClusterInfo
    update_mask: _field_mask_pb2.FieldMask
    def __init__(self, cluster_id: _Optional[str] = ..., resource: _Optional[_Union[ClusterInfo, _Mapping]] = ..., update_mask: _Optional[_Union[_field_mask_pb2.FieldMask, _Mapping]] = ...) -> None: ...

class UpdateClusterLimitsResponse(_message.Message):
    __slots__ = ("cluster",)
    CLUSTER_FIELD_NUMBER: _ClassVar[int]
    cluster: ClusterInfo
    def __init__(self, cluster: _Optional[_Union[ClusterInfo, _Mapping]] = ...) -> None: ...

class RecordClusterVerificationRequest(_message.Message):
    __slots__ = ("cluster_id", "connection_fingerprint")
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    CONNECTION_FINGERPRINT_FIELD_NUMBER: _ClassVar[int]
    cluster_id: str
    connection_fingerprint: str
    def __init__(self, cluster_id: _Optional[str] = ..., connection_fingerprint: _Optional[str] = ...) -> None: ...

class RecordClusterVerificationResponse(_message.Message):
    __slots__ = ("cluster",)
    CLUSTER_FIELD_NUMBER: _ClassVar[int]
    cluster: ClusterInfo
    def __init__(self, cluster: _Optional[_Union[ClusterInfo, _Mapping]] = ...) -> None: ...

class RemoveClusterRequest(_message.Message):
    __slots__ = ("cluster_id",)
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    cluster_id: str
    def __init__(self, cluster_id: _Optional[str] = ...) -> None: ...

class RemoveClusterResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class EnableCoreServicesForInternalProjectRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class EnableCoreServicesForInternalProjectResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class CheckTaskOpenRequest(_message.Message):
    __slots__ = ("project_id", "task_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    TASK_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    task_id: str
    def __init__(self, project_id: _Optional[str] = ..., task_id: _Optional[str] = ...) -> None: ...

class CheckTaskOpenResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class GetProjectStateRequest(_message.Message):
    __slots__ = ("project_id",)
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    def __init__(self, project_id: _Optional[str] = ...) -> None: ...

class GetProjectStateResponse(_message.Message):
    __slots__ = ("deleted", "cluster_id", "delete_requested", "deleting")
    DELETED_FIELD_NUMBER: _ClassVar[int]
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    DELETE_REQUESTED_FIELD_NUMBER: _ClassVar[int]
    DELETING_FIELD_NUMBER: _ClassVar[int]
    deleted: bool
    cluster_id: str
    delete_requested: bool
    deleting: bool
    def __init__(self, deleted: _Optional[bool] = ..., cluster_id: _Optional[str] = ..., delete_requested: _Optional[bool] = ..., deleting: _Optional[bool] = ...) -> None: ...

class FindMissingResourcesRequest(_message.Message):
    __slots__ = ("project_ids", "environment_ids")
    PROJECT_IDS_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_IDS_FIELD_NUMBER: _ClassVar[int]
    project_ids: _containers.RepeatedScalarFieldContainer[str]
    environment_ids: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, project_ids: _Optional[_Iterable[str]] = ..., environment_ids: _Optional[_Iterable[str]] = ...) -> None: ...

class FindMissingResourcesResponse(_message.Message):
    __slots__ = ("missing_project_ids", "missing_environment_ids")
    MISSING_PROJECT_IDS_FIELD_NUMBER: _ClassVar[int]
    MISSING_ENVIRONMENT_IDS_FIELD_NUMBER: _ClassVar[int]
    missing_project_ids: _containers.RepeatedScalarFieldContainer[str]
    missing_environment_ids: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, missing_project_ids: _Optional[_Iterable[str]] = ..., missing_environment_ids: _Optional[_Iterable[str]] = ...) -> None: ...

class GetProjectOrganizationsRequest(_message.Message):
    __slots__ = ("project_ids",)
    PROJECT_IDS_FIELD_NUMBER: _ClassVar[int]
    project_ids: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, project_ids: _Optional[_Iterable[str]] = ...) -> None: ...

class GetProjectOrganizationsResponse(_message.Message):
    __slots__ = ("organization_ids",)
    class OrganizationIdsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    ORGANIZATION_IDS_FIELD_NUMBER: _ClassVar[int]
    organization_ids: _containers.ScalarMap[str, str]
    def __init__(self, organization_ids: _Optional[_Mapping[str, str]] = ...) -> None: ...

class ListProjectIdsByOrganizationRequest(_message.Message):
    __slots__ = ("organization_id", "page_size", "page_token")
    ORGANIZATION_ID_FIELD_NUMBER: _ClassVar[int]
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    organization_id: str
    page_size: int
    page_token: str
    def __init__(self, organization_id: _Optional[str] = ..., page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class ListProjectIdsByOrganizationResponse(_message.Message):
    __slots__ = ("project_ids", "next_page_token")
    PROJECT_IDS_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    project_ids: _containers.RepeatedScalarFieldContainer[str]
    next_page_token: str
    def __init__(self, project_ids: _Optional[_Iterable[str]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class GetEnvironmentPlacementRequest(_message.Message):
    __slots__ = ("environment_id",)
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    environment_id: str
    def __init__(self, environment_id: _Optional[str] = ...) -> None: ...

class GetEnvironmentPlacementResponse(_message.Message):
    __slots__ = ("project_id", "cluster_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    cluster_id: str
    def __init__(self, project_id: _Optional[str] = ..., cluster_id: _Optional[str] = ...) -> None: ...

class RetryProjectDeletionTaskRequest(_message.Message):
    __slots__ = ("project_id", "service_name")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    SERVICE_NAME_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    service_name: str
    def __init__(self, project_id: _Optional[str] = ..., service_name: _Optional[str] = ...) -> None: ...

class RetryProjectDeletionTaskResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class SkipProjectDeletionTaskRequest(_message.Message):
    __slots__ = ("project_id", "service_name", "reason")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    SERVICE_NAME_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    service_name: str
    reason: str
    def __init__(self, project_id: _Optional[str] = ..., service_name: _Optional[str] = ..., reason: _Optional[str] = ...) -> None: ...

class SkipProjectDeletionTaskResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class GetProjectDeletionRequest(_message.Message):
    __slots__ = ("project_id",)
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    def __init__(self, project_id: _Optional[str] = ...) -> None: ...

class GetProjectDeletionResponse(_message.Message):
    __slots__ = ("state", "delete_request_time", "grace_period_expire_time", "tasks", "edges", "status")
    STATE_FIELD_NUMBER: _ClassVar[int]
    DELETE_REQUEST_TIME_FIELD_NUMBER: _ClassVar[int]
    GRACE_PERIOD_EXPIRE_TIME_FIELD_NUMBER: _ClassVar[int]
    TASKS_FIELD_NUMBER: _ClassVar[int]
    EDGES_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    state: _project_pb2.ProjectState
    delete_request_time: _timestamp_pb2.Timestamp
    grace_period_expire_time: _timestamp_pb2.Timestamp
    tasks: _containers.RepeatedCompositeFieldContainer[ProjectDeletionTask]
    edges: _containers.RepeatedCompositeFieldContainer[ProjectDeletionEdge]
    status: _status_pb2.ResourceStatus
    def __init__(self, state: _Optional[_Union[_project_pb2.ProjectState, str]] = ..., delete_request_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., grace_period_expire_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., tasks: _Optional[_Iterable[_Union[ProjectDeletionTask, _Mapping]]] = ..., edges: _Optional[_Iterable[_Union[ProjectDeletionEdge, _Mapping]]] = ..., status: _Optional[_Union[_status_pb2.ResourceStatus, _Mapping]] = ...) -> None: ...

class ListProjectDeletionsRequest(_message.Message):
    __slots__ = ("state_filter", "page_size", "page_token")
    STATE_FILTER_FIELD_NUMBER: _ClassVar[int]
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    state_filter: _containers.RepeatedScalarFieldContainer[_project_pb2.ProjectState]
    page_size: int
    page_token: str
    def __init__(self, state_filter: _Optional[_Iterable[_Union[_project_pb2.ProjectState, str]]] = ..., page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class ListProjectDeletionsResponse(_message.Message):
    __slots__ = ("deletions", "next_page_token")
    DELETIONS_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    deletions: _containers.RepeatedCompositeFieldContainer[ProjectDeletionSummary]
    next_page_token: str
    def __init__(self, deletions: _Optional[_Iterable[_Union[ProjectDeletionSummary, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class ProjectDeletionSummary(_message.Message):
    __slots__ = ("project_id", "name", "state", "delete_request_time", "grace_period_expire_time", "task_counts", "status")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    DELETE_REQUEST_TIME_FIELD_NUMBER: _ClassVar[int]
    GRACE_PERIOD_EXPIRE_TIME_FIELD_NUMBER: _ClassVar[int]
    TASK_COUNTS_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    name: str
    state: _project_pb2.ProjectState
    delete_request_time: _timestamp_pb2.Timestamp
    grace_period_expire_time: _timestamp_pb2.Timestamp
    task_counts: ProjectDeletionTaskCounts
    status: _status_pb2.ResourceStatus
    def __init__(self, project_id: _Optional[str] = ..., name: _Optional[str] = ..., state: _Optional[_Union[_project_pb2.ProjectState, str]] = ..., delete_request_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., grace_period_expire_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., task_counts: _Optional[_Union[ProjectDeletionTaskCounts, _Mapping]] = ..., status: _Optional[_Union[_status_pb2.ResourceStatus, _Mapping]] = ...) -> None: ...

class ProjectDeletionTaskCounts(_message.Message):
    __slots__ = ("pending", "in_progress", "done", "failed", "skipped")
    PENDING_FIELD_NUMBER: _ClassVar[int]
    IN_PROGRESS_FIELD_NUMBER: _ClassVar[int]
    DONE_FIELD_NUMBER: _ClassVar[int]
    FAILED_FIELD_NUMBER: _ClassVar[int]
    SKIPPED_FIELD_NUMBER: _ClassVar[int]
    pending: int
    in_progress: int
    done: int
    failed: int
    skipped: int
    def __init__(self, pending: _Optional[int] = ..., in_progress: _Optional[int] = ..., done: _Optional[int] = ..., failed: _Optional[int] = ..., skipped: _Optional[int] = ...) -> None: ...

class ProjectDeletionTask(_message.Message):
    __slots__ = ("service_name", "stage", "state", "attempts", "last_error", "update_time", "skipped_by", "skip_reason")
    SERVICE_NAME_FIELD_NUMBER: _ClassVar[int]
    STAGE_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    ATTEMPTS_FIELD_NUMBER: _ClassVar[int]
    LAST_ERROR_FIELD_NUMBER: _ClassVar[int]
    UPDATE_TIME_FIELD_NUMBER: _ClassVar[int]
    SKIPPED_BY_FIELD_NUMBER: _ClassVar[int]
    SKIP_REASON_FIELD_NUMBER: _ClassVar[int]
    service_name: str
    stage: int
    state: ProjectDeletionTaskState
    attempts: int
    last_error: str
    update_time: _timestamp_pb2.Timestamp
    skipped_by: str
    skip_reason: str
    def __init__(self, service_name: _Optional[str] = ..., stage: _Optional[int] = ..., state: _Optional[_Union[ProjectDeletionTaskState, str]] = ..., attempts: _Optional[int] = ..., last_error: _Optional[str] = ..., update_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., skipped_by: _Optional[str] = ..., skip_reason: _Optional[str] = ...) -> None: ...

class ProjectDeletionEdge(_message.Message):
    __slots__ = ("from_service", "to_service", "kind")
    FROM_SERVICE_FIELD_NUMBER: _ClassVar[int]
    TO_SERVICE_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    from_service: str
    to_service: str
    kind: ProjectDeletionEdgeKind
    def __init__(self, from_service: _Optional[str] = ..., to_service: _Optional[str] = ..., kind: _Optional[_Union[ProjectDeletionEdgeKind, str]] = ...) -> None: ...
