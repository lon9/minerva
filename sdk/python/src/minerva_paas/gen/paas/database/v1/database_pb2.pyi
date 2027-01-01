import datetime

from google.protobuf import field_mask_pb2 as _field_mask_pb2
from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.common.v1 import status_pb2 as _status_pb2
from minerva_paas.gen.paas.api.v1 import options_pb2 as _options_pb2
from minerva_paas.gen.paas.common.v1 import limits_pb2 as _limits_pb2
from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class DatabaseEngine(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    DATABASE_ENGINE_UNSPECIFIED: _ClassVar[DatabaseEngine]
    DATABASE_ENGINE_POSTGRES: _ClassVar[DatabaseEngine]

class DatabasePlan(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    DATABASE_PLAN_UNSPECIFIED: _ClassVar[DatabasePlan]
    DATABASE_PLAN_NANO: _ClassVar[DatabasePlan]
    DATABASE_PLAN_SMALL: _ClassVar[DatabasePlan]
    DATABASE_PLAN_MEDIUM: _ClassVar[DatabasePlan]
DATABASE_ENGINE_UNSPECIFIED: DatabaseEngine
DATABASE_ENGINE_POSTGRES: DatabaseEngine
DATABASE_PLAN_UNSPECIFIED: DatabasePlan
DATABASE_PLAN_NANO: DatabasePlan
DATABASE_PLAN_SMALL: DatabasePlan
DATABASE_PLAN_MEDIUM: DatabasePlan

class DatabaseEndpoint(_message.Message):
    __slots__ = ("host", "port")
    HOST_FIELD_NUMBER: _ClassVar[int]
    PORT_FIELD_NUMBER: _ClassVar[int]
    host: str
    port: int
    def __init__(self, host: _Optional[str] = ..., port: _Optional[int] = ...) -> None: ...

class DatabaseStatus(_message.Message):
    __slots__ = ("phase", "reason", "message", "endpoint", "ready_instances", "last_successful_backup_time", "earliest_recovery_time")
    PHASE_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    ENDPOINT_FIELD_NUMBER: _ClassVar[int]
    READY_INSTANCES_FIELD_NUMBER: _ClassVar[int]
    LAST_SUCCESSFUL_BACKUP_TIME_FIELD_NUMBER: _ClassVar[int]
    EARLIEST_RECOVERY_TIME_FIELD_NUMBER: _ClassVar[int]
    phase: _status_pb2.ResourcePhase
    reason: str
    message: str
    endpoint: DatabaseEndpoint
    ready_instances: int
    last_successful_backup_time: _timestamp_pb2.Timestamp
    earliest_recovery_time: _timestamp_pb2.Timestamp
    def __init__(self, phase: _Optional[_Union[_status_pb2.ResourcePhase, str]] = ..., reason: _Optional[str] = ..., message: _Optional[str] = ..., endpoint: _Optional[_Union[DatabaseEndpoint, _Mapping]] = ..., ready_instances: _Optional[int] = ..., last_successful_backup_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., earliest_recovery_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class Database(_message.Message):
    __slots__ = ("database_id", "project_id", "environment_id", "display_name", "engine", "version", "plan", "storage_gb", "high_availability", "suspended", "deletion_protection", "status", "create_time", "name", "etag", "labels", "extensions")
    class LabelsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    DATABASE_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DISPLAY_NAME_FIELD_NUMBER: _ClassVar[int]
    ENGINE_FIELD_NUMBER: _ClassVar[int]
    VERSION_FIELD_NUMBER: _ClassVar[int]
    PLAN_FIELD_NUMBER: _ClassVar[int]
    STORAGE_GB_FIELD_NUMBER: _ClassVar[int]
    HIGH_AVAILABILITY_FIELD_NUMBER: _ClassVar[int]
    SUSPENDED_FIELD_NUMBER: _ClassVar[int]
    DELETION_PROTECTION_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    ETAG_FIELD_NUMBER: _ClassVar[int]
    LABELS_FIELD_NUMBER: _ClassVar[int]
    EXTENSIONS_FIELD_NUMBER: _ClassVar[int]
    database_id: str
    project_id: str
    environment_id: str
    display_name: str
    engine: DatabaseEngine
    version: str
    plan: DatabasePlan
    storage_gb: int
    high_availability: bool
    suspended: bool
    deletion_protection: bool
    status: DatabaseStatus
    create_time: _timestamp_pb2.Timestamp
    name: str
    etag: str
    labels: _containers.ScalarMap[str, str]
    extensions: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, database_id: _Optional[str] = ..., project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., display_name: _Optional[str] = ..., engine: _Optional[_Union[DatabaseEngine, str]] = ..., version: _Optional[str] = ..., plan: _Optional[_Union[DatabasePlan, str]] = ..., storage_gb: _Optional[int] = ..., high_availability: _Optional[bool] = ..., suspended: _Optional[bool] = ..., deletion_protection: _Optional[bool] = ..., status: _Optional[_Union[DatabaseStatus, _Mapping]] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., name: _Optional[str] = ..., etag: _Optional[str] = ..., labels: _Optional[_Mapping[str, str]] = ..., extensions: _Optional[_Iterable[str]] = ...) -> None: ...

class CreateDatabaseRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "display_name", "version", "plan", "storage_gb", "high_availability", "deletion_protection", "restore_from", "name", "labels", "extensions")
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
    VERSION_FIELD_NUMBER: _ClassVar[int]
    PLAN_FIELD_NUMBER: _ClassVar[int]
    STORAGE_GB_FIELD_NUMBER: _ClassVar[int]
    HIGH_AVAILABILITY_FIELD_NUMBER: _ClassVar[int]
    DELETION_PROTECTION_FIELD_NUMBER: _ClassVar[int]
    RESTORE_FROM_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    LABELS_FIELD_NUMBER: _ClassVar[int]
    EXTENSIONS_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    display_name: str
    version: str
    plan: DatabasePlan
    storage_gb: int
    high_availability: bool
    deletion_protection: bool
    restore_from: RestoreFrom
    name: str
    labels: _containers.ScalarMap[str, str]
    extensions: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., display_name: _Optional[str] = ..., version: _Optional[str] = ..., plan: _Optional[_Union[DatabasePlan, str]] = ..., storage_gb: _Optional[int] = ..., high_availability: _Optional[bool] = ..., deletion_protection: _Optional[bool] = ..., restore_from: _Optional[_Union[RestoreFrom, _Mapping]] = ..., name: _Optional[str] = ..., labels: _Optional[_Mapping[str, str]] = ..., extensions: _Optional[_Iterable[str]] = ...) -> None: ...

class RestoreFrom(_message.Message):
    __slots__ = ("database_id", "target_time")
    DATABASE_ID_FIELD_NUMBER: _ClassVar[int]
    TARGET_TIME_FIELD_NUMBER: _ClassVar[int]
    database_id: str
    target_time: _timestamp_pb2.Timestamp
    def __init__(self, database_id: _Optional[str] = ..., target_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class GetDatabaseRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "database_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DATABASE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    database_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., database_id: _Optional[str] = ...) -> None: ...

class ListDatabasesRequest(_message.Message):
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

class ListDatabasesResponse(_message.Message):
    __slots__ = ("databases", "next_page_token")
    DATABASES_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    databases: _containers.RepeatedCompositeFieldContainer[Database]
    next_page_token: str
    def __init__(self, databases: _Optional[_Iterable[_Union[Database, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class UpdateDatabaseRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "database_id", "resource", "update_mask")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DATABASE_ID_FIELD_NUMBER: _ClassVar[int]
    RESOURCE_FIELD_NUMBER: _ClassVar[int]
    UPDATE_MASK_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    database_id: str
    resource: Database
    update_mask: _field_mask_pb2.FieldMask
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., database_id: _Optional[str] = ..., resource: _Optional[_Union[Database, _Mapping]] = ..., update_mask: _Optional[_Union[_field_mask_pb2.FieldMask, _Mapping]] = ...) -> None: ...

class DeleteDatabaseRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "database_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DATABASE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    database_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., database_id: _Optional[str] = ...) -> None: ...

class DeleteDatabaseResponse(_message.Message):
    __slots__ = ("referencing_config_revisions",)
    REFERENCING_CONFIG_REVISIONS_FIELD_NUMBER: _ClassVar[int]
    referencing_config_revisions: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, referencing_config_revisions: _Optional[_Iterable[str]] = ...) -> None: ...

class StopDatabaseRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "database_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DATABASE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    database_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., database_id: _Optional[str] = ...) -> None: ...

class StartDatabaseRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "database_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DATABASE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    database_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., database_id: _Optional[str] = ...) -> None: ...

class GetConnectionInfoRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "database_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DATABASE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    database_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., database_id: _Optional[str] = ...) -> None: ...

class ConnectionInfo(_message.Message):
    __slots__ = ("host", "port", "dbname", "user", "ca_cert", "uri")
    HOST_FIELD_NUMBER: _ClassVar[int]
    PORT_FIELD_NUMBER: _ClassVar[int]
    DBNAME_FIELD_NUMBER: _ClassVar[int]
    USER_FIELD_NUMBER: _ClassVar[int]
    CA_CERT_FIELD_NUMBER: _ClassVar[int]
    URI_FIELD_NUMBER: _ClassVar[int]
    host: str
    port: int
    dbname: str
    user: str
    ca_cert: str
    uri: str
    def __init__(self, host: _Optional[str] = ..., port: _Optional[int] = ..., dbname: _Optional[str] = ..., user: _Optional[str] = ..., ca_cert: _Optional[str] = ..., uri: _Optional[str] = ...) -> None: ...

class ReadDatabaseCredentialsRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "database_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DATABASE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    database_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., database_id: _Optional[str] = ...) -> None: ...

class DatabaseCredentials(_message.Message):
    __slots__ = ("user", "password", "uri")
    USER_FIELD_NUMBER: _ClassVar[int]
    PASSWORD_FIELD_NUMBER: _ClassVar[int]
    URI_FIELD_NUMBER: _ClassVar[int]
    user: str
    password: str
    uri: str
    def __init__(self, user: _Optional[str] = ..., password: _Optional[str] = ..., uri: _Optional[str] = ...) -> None: ...

class RotateDatabaseCredentialsRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "database_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DATABASE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    database_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., database_id: _Optional[str] = ...) -> None: ...

class RotateDatabaseCredentialsResponse(_message.Message):
    __slots__ = ("referencing_config_revisions",)
    REFERENCING_CONFIG_REVISIONS_FIELD_NUMBER: _ClassVar[int]
    referencing_config_revisions: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, referencing_config_revisions: _Optional[_Iterable[str]] = ...) -> None: ...

class Backup(_message.Message):
    __slots__ = ("backup_id", "status", "manual", "start_time", "stop_time")
    BACKUP_ID_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    MANUAL_FIELD_NUMBER: _ClassVar[int]
    START_TIME_FIELD_NUMBER: _ClassVar[int]
    STOP_TIME_FIELD_NUMBER: _ClassVar[int]
    backup_id: str
    status: _status_pb2.ResourceStatus
    manual: bool
    start_time: _timestamp_pb2.Timestamp
    stop_time: _timestamp_pb2.Timestamp
    def __init__(self, backup_id: _Optional[str] = ..., status: _Optional[_Union[_status_pb2.ResourceStatus, _Mapping]] = ..., manual: _Optional[bool] = ..., start_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., stop_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class ListBackupsRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "database_id", "page_size", "page_token")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DATABASE_ID_FIELD_NUMBER: _ClassVar[int]
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    database_id: str
    page_size: int
    page_token: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., database_id: _Optional[str] = ..., page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class ListBackupsResponse(_message.Message):
    __slots__ = ("backups", "next_page_token")
    BACKUPS_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    backups: _containers.RepeatedCompositeFieldContainer[Backup]
    next_page_token: str
    def __init__(self, backups: _Optional[_Iterable[_Union[Backup, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class TriggerBackupRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "database_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DATABASE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    database_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., database_id: _Optional[str] = ...) -> None: ...

class ListRestorePointsRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "database_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DATABASE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    database_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., database_id: _Optional[str] = ...) -> None: ...

class RestorePoints(_message.Message):
    __slots__ = ("earliest_recovery_time", "last_successful_backup_time")
    EARLIEST_RECOVERY_TIME_FIELD_NUMBER: _ClassVar[int]
    LAST_SUCCESSFUL_BACKUP_TIME_FIELD_NUMBER: _ClassVar[int]
    earliest_recovery_time: _timestamp_pb2.Timestamp
    last_successful_backup_time: _timestamp_pb2.Timestamp
    def __init__(self, earliest_recovery_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., last_successful_backup_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class GetUsageRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "database_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    DATABASE_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    database_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., database_id: _Optional[str] = ...) -> None: ...

class DatabaseUsage(_message.Message):
    __slots__ = ("storage_provisioned_gb", "storage_used_bytes", "connections", "sample_time", "last_successful_backup_time")
    STORAGE_PROVISIONED_GB_FIELD_NUMBER: _ClassVar[int]
    STORAGE_USED_BYTES_FIELD_NUMBER: _ClassVar[int]
    CONNECTIONS_FIELD_NUMBER: _ClassVar[int]
    SAMPLE_TIME_FIELD_NUMBER: _ClassVar[int]
    LAST_SUCCESSFUL_BACKUP_TIME_FIELD_NUMBER: _ClassVar[int]
    storage_provisioned_gb: int
    storage_used_bytes: int
    connections: int
    sample_time: _timestamp_pb2.Timestamp
    last_successful_backup_time: _timestamp_pb2.Timestamp
    def __init__(self, storage_provisioned_gb: _Optional[int] = ..., storage_used_bytes: _Optional[int] = ..., connections: _Optional[int] = ..., sample_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., last_successful_backup_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class GetLimitsRequest(_message.Message):
    __slots__ = ("project_id",)
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    def __init__(self, project_id: _Optional[str] = ...) -> None: ...

class GetLimitsResponse(_message.Message):
    __slots__ = ("limits",)
    LIMITS_FIELD_NUMBER: _ClassVar[int]
    limits: _containers.RepeatedCompositeFieldContainer[_limits_pb2.ResourceLimit]
    def __init__(self, limits: _Optional[_Iterable[_Union[_limits_pb2.ResourceLimit, _Mapping]]] = ...) -> None: ...
