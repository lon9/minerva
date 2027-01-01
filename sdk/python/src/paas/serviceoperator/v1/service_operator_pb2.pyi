from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class PermissionTier(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PERMISSION_TIER_UNSPECIFIED: _ClassVar[PermissionTier]
    PERMISSION_TIER_READER: _ClassVar[PermissionTier]
    PERMISSION_TIER_WRITER: _ClassVar[PermissionTier]
    PERMISSION_TIER_ADMIN: _ClassVar[PermissionTier]

class Enablement(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    ENABLEMENT_UNSPECIFIED: _ClassVar[Enablement]
    ENABLEMENT_ALWAYS_ON: _ClassVar[Enablement]
    ENABLEMENT_OPT_IN: _ClassVar[Enablement]
PERMISSION_TIER_UNSPECIFIED: PermissionTier
PERMISSION_TIER_READER: PermissionTier
PERMISSION_TIER_WRITER: PermissionTier
PERMISSION_TIER_ADMIN: PermissionTier
ENABLEMENT_UNSPECIFIED: Enablement
ENABLEMENT_ALWAYS_ON: Enablement
ENABLEMENT_OPT_IN: Enablement

class PermissionSpec(_message.Message):
    __slots__ = ("key", "tier")
    KEY_FIELD_NUMBER: _ClassVar[int]
    TIER_FIELD_NUMBER: _ClassVar[int]
    key: str
    tier: PermissionTier
    def __init__(self, key: _Optional[str] = ..., tier: _Optional[_Union[PermissionTier, str]] = ...) -> None: ...

class PredefinedRoleSpec(_message.Message):
    __slots__ = ("name", "permission_keys")
    NAME_FIELD_NUMBER: _ClassVar[int]
    PERMISSION_KEYS_FIELD_NUMBER: _ClassVar[int]
    name: str
    permission_keys: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, name: _Optional[str] = ..., permission_keys: _Optional[_Iterable[str]] = ...) -> None: ...

class DescribeCatalogRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class DescribeCatalogResponse(_message.Message):
    __slots__ = ("permissions", "predefined_roles", "lifecycle")
    PERMISSIONS_FIELD_NUMBER: _ClassVar[int]
    PREDEFINED_ROLES_FIELD_NUMBER: _ClassVar[int]
    LIFECYCLE_FIELD_NUMBER: _ClassVar[int]
    permissions: _containers.RepeatedCompositeFieldContainer[PermissionSpec]
    predefined_roles: _containers.RepeatedCompositeFieldContainer[PredefinedRoleSpec]
    lifecycle: ServiceLifecycleSpec
    def __init__(self, permissions: _Optional[_Iterable[_Union[PermissionSpec, _Mapping]]] = ..., predefined_roles: _Optional[_Iterable[_Union[PredefinedRoleSpec, _Mapping]]] = ..., lifecycle: _Optional[_Union[ServiceLifecycleSpec, _Mapping]] = ...) -> None: ...

class ServiceDependency(_message.Message):
    __slots__ = ("service_name", "kind")
    class Kind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
        __slots__ = ()
        KIND_UNSPECIFIED: _ClassVar[ServiceDependency.Kind]
        KIND_HARD: _ClassVar[ServiceDependency.Kind]
        KIND_SOFT: _ClassVar[ServiceDependency.Kind]
        KIND_CLEANUP: _ClassVar[ServiceDependency.Kind]
    KIND_UNSPECIFIED: ServiceDependency.Kind
    KIND_HARD: ServiceDependency.Kind
    KIND_SOFT: ServiceDependency.Kind
    KIND_CLEANUP: ServiceDependency.Kind
    SERVICE_NAME_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    service_name: str
    kind: ServiceDependency.Kind
    def __init__(self, service_name: _Optional[str] = ..., kind: _Optional[_Union[ServiceDependency.Kind, str]] = ...) -> None: ...

class ServiceLifecycleSpec(_message.Message):
    __slots__ = ("enablement", "depends_on", "handles_project_deletion", "grantable_roles", "description")
    ENABLEMENT_FIELD_NUMBER: _ClassVar[int]
    DEPENDS_ON_FIELD_NUMBER: _ClassVar[int]
    HANDLES_PROJECT_DELETION_FIELD_NUMBER: _ClassVar[int]
    GRANTABLE_ROLES_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    enablement: Enablement
    depends_on: _containers.RepeatedCompositeFieldContainer[ServiceDependency]
    handles_project_deletion: bool
    grantable_roles: _containers.RepeatedScalarFieldContainer[str]
    description: str
    def __init__(self, enablement: _Optional[_Union[Enablement, str]] = ..., depends_on: _Optional[_Iterable[_Union[ServiceDependency, _Mapping]]] = ..., handles_project_deletion: _Optional[bool] = ..., grantable_roles: _Optional[_Iterable[str]] = ..., description: _Optional[str] = ...) -> None: ...

class OnProjectServiceEnabledRequest(_message.Message):
    __slots__ = ("project_id",)
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    def __init__(self, project_id: _Optional[str] = ...) -> None: ...

class OnProjectServiceEnabledResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class OnProjectDeletedRequest(_message.Message):
    __slots__ = ("project_id", "cluster_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    cluster_id: str
    def __init__(self, project_id: _Optional[str] = ..., cluster_id: _Optional[str] = ...) -> None: ...

class OnProjectDeletedResponse(_message.Message):
    __slots__ = ("status", "reason")
    class Status(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
        __slots__ = ()
        STATUS_UNSPECIFIED: _ClassVar[OnProjectDeletedResponse.Status]
        STATUS_DONE: _ClassVar[OnProjectDeletedResponse.Status]
        STATUS_IN_PROGRESS: _ClassVar[OnProjectDeletedResponse.Status]
        STATUS_FAILED: _ClassVar[OnProjectDeletedResponse.Status]
    STATUS_UNSPECIFIED: OnProjectDeletedResponse.Status
    STATUS_DONE: OnProjectDeletedResponse.Status
    STATUS_IN_PROGRESS: OnProjectDeletedResponse.Status
    STATUS_FAILED: OnProjectDeletedResponse.Status
    STATUS_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    status: OnProjectDeletedResponse.Status
    reason: str
    def __init__(self, status: _Optional[_Union[OnProjectDeletedResponse.Status, str]] = ..., reason: _Optional[str] = ...) -> None: ...

class OnEnvironmentDeletedRequest(_message.Message):
    __slots__ = ("environment_id", "project_id", "cluster_id")
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    environment_id: str
    project_id: str
    cluster_id: str
    def __init__(self, environment_id: _Optional[str] = ..., project_id: _Optional[str] = ..., cluster_id: _Optional[str] = ...) -> None: ...

class OnEnvironmentDeletedResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class OnTaskClosedRequest(_message.Message):
    __slots__ = ("project_id", "task_id", "cluster_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    TASK_ID_FIELD_NUMBER: _ClassVar[int]
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    task_id: str
    cluster_id: str
    def __init__(self, project_id: _Optional[str] = ..., task_id: _Optional[str] = ..., cluster_id: _Optional[str] = ...) -> None: ...

class OnTaskClosedResponse(_message.Message):
    __slots__ = ("status", "reason")
    class Status(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
        __slots__ = ()
        STATUS_UNSPECIFIED: _ClassVar[OnTaskClosedResponse.Status]
        STATUS_DONE: _ClassVar[OnTaskClosedResponse.Status]
        STATUS_IN_PROGRESS: _ClassVar[OnTaskClosedResponse.Status]
        STATUS_FAILED: _ClassVar[OnTaskClosedResponse.Status]
    STATUS_UNSPECIFIED: OnTaskClosedResponse.Status
    STATUS_DONE: OnTaskClosedResponse.Status
    STATUS_IN_PROGRESS: OnTaskClosedResponse.Status
    STATUS_FAILED: OnTaskClosedResponse.Status
    STATUS_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    status: OnTaskClosedResponse.Status
    reason: str
    def __init__(self, status: _Optional[_Union[OnTaskClosedResponse.Status, str]] = ..., reason: _Optional[str] = ...) -> None: ...
