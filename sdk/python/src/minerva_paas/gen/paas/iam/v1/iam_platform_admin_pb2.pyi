import datetime

from google.protobuf import field_mask_pb2 as _field_mask_pb2
from google.protobuf import timestamp_pb2 as _timestamp_pb2
from minerva_paas.gen.paas.api.v1 import options_pb2 as _options_pb2
from minerva_paas.gen.paas.iam.v1 import common_pb2 as _common_pb2
from minerva_paas.gen.paas.iam.v1 import iam_admin_pb2 as _iam_admin_pb2
from minerva_paas.gen.paas.mcp.v1 import annotations_pb2 as _annotations_pb2
from minerva_paas.gen.paas.serviceoperator.v1 import service_operator_pb2 as _service_operator_pb2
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
PERMISSION_TIER_UNSPECIFIED: PermissionTier
PERMISSION_TIER_READER: PermissionTier
PERMISSION_TIER_WRITER: PermissionTier
PERMISSION_TIER_ADMIN: PermissionTier

class RegisterPermissionRequest(_message.Message):
    __slots__ = ("service", "permission_key", "tier")
    SERVICE_FIELD_NUMBER: _ClassVar[int]
    PERMISSION_KEY_FIELD_NUMBER: _ClassVar[int]
    TIER_FIELD_NUMBER: _ClassVar[int]
    service: str
    permission_key: str
    tier: PermissionTier
    def __init__(self, service: _Optional[str] = ..., permission_key: _Optional[str] = ..., tier: _Optional[_Union[PermissionTier, str]] = ...) -> None: ...

class RegisterPermissionResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class RegisterPredefinedRoleRequest(_message.Message):
    __slots__ = ("name", "permission_keys")
    NAME_FIELD_NUMBER: _ClassVar[int]
    PERMISSION_KEYS_FIELD_NUMBER: _ClassVar[int]
    name: str
    permission_keys: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, name: _Optional[str] = ..., permission_keys: _Optional[_Iterable[str]] = ...) -> None: ...

class InitializeServiceCatalogRequest(_message.Message):
    __slots__ = ("service_name",)
    SERVICE_NAME_FIELD_NUMBER: _ClassVar[int]
    service_name: str
    def __init__(self, service_name: _Optional[str] = ...) -> None: ...

class InitializeServiceCatalogResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListRegisteredServicesRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class RegisteredService(_message.Message):
    __slots__ = ("service_name", "operator_endpoint", "lifecycle")
    SERVICE_NAME_FIELD_NUMBER: _ClassVar[int]
    OPERATOR_ENDPOINT_FIELD_NUMBER: _ClassVar[int]
    LIFECYCLE_FIELD_NUMBER: _ClassVar[int]
    service_name: str
    operator_endpoint: str
    lifecycle: _service_operator_pb2.ServiceLifecycleSpec
    def __init__(self, service_name: _Optional[str] = ..., operator_endpoint: _Optional[str] = ..., lifecycle: _Optional[_Union[_service_operator_pb2.ServiceLifecycleSpec, _Mapping]] = ...) -> None: ...

class ListRegisteredServicesResponse(_message.Message):
    __slots__ = ("services",)
    SERVICES_FIELD_NUMBER: _ClassVar[int]
    services: _containers.RepeatedCompositeFieldContainer[RegisteredService]
    def __init__(self, services: _Optional[_Iterable[_Union[RegisteredService, _Mapping]]] = ...) -> None: ...

class SeedIAMPermissionsRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class SeedIAMPermissionsResponse(_message.Message):
    __slots__ = ("admin_role",)
    ADMIN_ROLE_FIELD_NUMBER: _ClassVar[int]
    admin_role: _common_pb2.Role
    def __init__(self, admin_role: _Optional[_Union[_common_pb2.Role, _Mapping]] = ...) -> None: ...

class CreateInternalServiceAccountRequest(_message.Message):
    __slots__ = ("name",)
    NAME_FIELD_NUMBER: _ClassVar[int]
    name: str
    def __init__(self, name: _Optional[str] = ...) -> None: ...

class CreateInternalServiceAccountResponse(_message.Message):
    __slots__ = ("service_account", "client_secret", "already_existed", "hydra_client_id")
    SERVICE_ACCOUNT_FIELD_NUMBER: _ClassVar[int]
    CLIENT_SECRET_FIELD_NUMBER: _ClassVar[int]
    ALREADY_EXISTED_FIELD_NUMBER: _ClassVar[int]
    HYDRA_CLIENT_ID_FIELD_NUMBER: _ClassVar[int]
    service_account: _common_pb2.ServiceAccount
    client_secret: str
    already_existed: bool
    hydra_client_id: str
    def __init__(self, service_account: _Optional[_Union[_common_pb2.ServiceAccount, _Mapping]] = ..., client_secret: _Optional[str] = ..., already_existed: _Optional[bool] = ..., hydra_client_id: _Optional[str] = ...) -> None: ...

class ListInternalServiceAccountsRequest(_message.Message):
    __slots__ = ("page_size", "page_token")
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    page_size: int
    page_token: str
    def __init__(self, page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class ListInternalServiceAccountsResponse(_message.Message):
    __slots__ = ("service_accounts", "next_page_token")
    SERVICE_ACCOUNTS_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    service_accounts: _containers.RepeatedCompositeFieldContainer[_common_pb2.ServiceAccount]
    next_page_token: str
    def __init__(self, service_accounts: _Optional[_Iterable[_Union[_common_pb2.ServiceAccount, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class ListProjectServiceAccountsRequest(_message.Message):
    __slots__ = ("project_id", "page_size", "page_token")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    page_size: int
    page_token: str
    def __init__(self, project_id: _Optional[str] = ..., page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class ListProjectServiceAccountsResponse(_message.Message):
    __slots__ = ("service_accounts", "next_page_token")
    SERVICE_ACCOUNTS_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    service_accounts: _containers.RepeatedCompositeFieldContainer[_common_pb2.ServiceAccount]
    next_page_token: str
    def __init__(self, service_accounts: _Optional[_Iterable[_Union[_common_pb2.ServiceAccount, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class RotateServiceAccountSecretRequest(_message.Message):
    __slots__ = ("service_account_id",)
    SERVICE_ACCOUNT_ID_FIELD_NUMBER: _ClassVar[int]
    service_account_id: str
    def __init__(self, service_account_id: _Optional[str] = ...) -> None: ...

class RotateServiceAccountSecretResponse(_message.Message):
    __slots__ = ("hydra_client_id", "client_secret")
    HYDRA_CLIENT_ID_FIELD_NUMBER: _ClassVar[int]
    CLIENT_SECRET_FIELD_NUMBER: _ClassVar[int]
    hydra_client_id: str
    client_secret: str
    def __init__(self, hydra_client_id: _Optional[str] = ..., client_secret: _Optional[str] = ...) -> None: ...

class CreateAccessRequestRequest(_message.Message):
    __slots__ = ("project_id", "requested_role_id", "reason")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    REQUESTED_ROLE_ID_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    requested_role_id: str
    reason: str
    def __init__(self, project_id: _Optional[str] = ..., requested_role_id: _Optional[str] = ..., reason: _Optional[str] = ...) -> None: ...

class WithdrawAccessRequestRequest(_message.Message):
    __slots__ = ("access_request_id",)
    ACCESS_REQUEST_ID_FIELD_NUMBER: _ClassVar[int]
    access_request_id: str
    def __init__(self, access_request_id: _Optional[str] = ...) -> None: ...

class ListPlatformAccessRequestsRequest(_message.Message):
    __slots__ = ("page_size", "page_token")
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    page_size: int
    page_token: str
    def __init__(self, page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class WhoAmIRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class WhoAmIResponse(_message.Message):
    __slots__ = ("user_id", "is_operator")
    USER_ID_FIELD_NUMBER: _ClassVar[int]
    IS_OPERATOR_FIELD_NUMBER: _ClassVar[int]
    user_id: str
    is_operator: bool
    def __init__(self, user_id: _Optional[str] = ..., is_operator: _Optional[bool] = ...) -> None: ...

class GrantOperatorRequest(_message.Message):
    __slots__ = ("user_id",)
    USER_ID_FIELD_NUMBER: _ClassVar[int]
    user_id: str
    def __init__(self, user_id: _Optional[str] = ...) -> None: ...

class GrantOperatorResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class RevokeOperatorRequest(_message.Message):
    __slots__ = ("user_id",)
    USER_ID_FIELD_NUMBER: _ClassVar[int]
    user_id: str
    def __init__(self, user_id: _Optional[str] = ...) -> None: ...

class RevokeOperatorResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class DeactivateUserRequest(_message.Message):
    __slots__ = ("user_id",)
    USER_ID_FIELD_NUMBER: _ClassVar[int]
    user_id: str
    def __init__(self, user_id: _Optional[str] = ...) -> None: ...

class DeactivateUserResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ReactivateUserRequest(_message.Message):
    __slots__ = ("user_id",)
    USER_ID_FIELD_NUMBER: _ClassVar[int]
    user_id: str
    def __init__(self, user_id: _Optional[str] = ...) -> None: ...

class ReactivateUserResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class RemovePrincipalFromOrganizationRequest(_message.Message):
    __slots__ = ("organization_id", "principal_id")
    ORGANIZATION_ID_FIELD_NUMBER: _ClassVar[int]
    PRINCIPAL_ID_FIELD_NUMBER: _ClassVar[int]
    organization_id: str
    principal_id: str
    def __init__(self, organization_id: _Optional[str] = ..., principal_id: _Optional[str] = ...) -> None: ...

class RemovePrincipalFromOrganizationResponse(_message.Message):
    __slots__ = ("affected_project_count",)
    AFFECTED_PROJECT_COUNT_FIELD_NUMBER: _ClassVar[int]
    affected_project_count: int
    def __init__(self, affected_project_count: _Optional[int] = ...) -> None: ...

class ListAllUsersRequest(_message.Message):
    __slots__ = ("page_size", "page_token")
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    page_size: int
    page_token: str
    def __init__(self, page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class ListOperatorsRequest(_message.Message):
    __slots__ = ("page_size", "page_token")
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    page_size: int
    page_token: str
    def __init__(self, page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class ListOperatorsResponse(_message.Message):
    __slots__ = ("user_ids", "next_page_token")
    USER_IDS_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    user_ids: _containers.RepeatedScalarFieldContainer[str]
    next_page_token: str
    def __init__(self, user_ids: _Optional[_Iterable[str]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class RegisterTrustedSystemServiceRequest(_message.Message):
    __slots__ = ("service_account_id", "service_name", "operator_endpoint", "service_group")
    SERVICE_ACCOUNT_ID_FIELD_NUMBER: _ClassVar[int]
    SERVICE_NAME_FIELD_NUMBER: _ClassVar[int]
    OPERATOR_ENDPOINT_FIELD_NUMBER: _ClassVar[int]
    SERVICE_GROUP_FIELD_NUMBER: _ClassVar[int]
    service_account_id: str
    service_name: str
    operator_endpoint: str
    service_group: str
    def __init__(self, service_account_id: _Optional[str] = ..., service_name: _Optional[str] = ..., operator_endpoint: _Optional[str] = ..., service_group: _Optional[str] = ...) -> None: ...

class RegisterTrustedSystemServiceResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class RevokeTrustedSystemServiceRequest(_message.Message):
    __slots__ = ("service_account_id",)
    SERVICE_ACCOUNT_ID_FIELD_NUMBER: _ClassVar[int]
    service_account_id: str
    def __init__(self, service_account_id: _Optional[str] = ...) -> None: ...

class RevokeTrustedSystemServiceResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class JoinServiceGroupRequest(_message.Message):
    __slots__ = ("service_account_id", "service")
    SERVICE_ACCOUNT_ID_FIELD_NUMBER: _ClassVar[int]
    SERVICE_FIELD_NUMBER: _ClassVar[int]
    service_account_id: str
    service: str
    def __init__(self, service_account_id: _Optional[str] = ..., service: _Optional[str] = ...) -> None: ...

class JoinServiceGroupResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class LeaveServiceGroupRequest(_message.Message):
    __slots__ = ("service_account_id", "service")
    SERVICE_ACCOUNT_ID_FIELD_NUMBER: _ClassVar[int]
    SERVICE_FIELD_NUMBER: _ClassVar[int]
    service_account_id: str
    service: str
    def __init__(self, service_account_id: _Optional[str] = ..., service: _Optional[str] = ...) -> None: ...

class LeaveServiceGroupResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListTrustedSystemServicesRequest(_message.Message):
    __slots__ = ("page_size", "page_token")
    PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    page_size: int
    page_token: str
    def __init__(self, page_size: _Optional[int] = ..., page_token: _Optional[str] = ...) -> None: ...

class TrustedSystemService(_message.Message):
    __slots__ = ("service_account_id", "granted_by", "grant_time", "service_name", "operator_endpoint", "service_group", "receives_operator_notifications")
    SERVICE_ACCOUNT_ID_FIELD_NUMBER: _ClassVar[int]
    GRANTED_BY_FIELD_NUMBER: _ClassVar[int]
    GRANT_TIME_FIELD_NUMBER: _ClassVar[int]
    SERVICE_NAME_FIELD_NUMBER: _ClassVar[int]
    OPERATOR_ENDPOINT_FIELD_NUMBER: _ClassVar[int]
    SERVICE_GROUP_FIELD_NUMBER: _ClassVar[int]
    RECEIVES_OPERATOR_NOTIFICATIONS_FIELD_NUMBER: _ClassVar[int]
    service_account_id: str
    granted_by: str
    grant_time: _timestamp_pb2.Timestamp
    service_name: str
    operator_endpoint: str
    service_group: str
    receives_operator_notifications: bool
    def __init__(self, service_account_id: _Optional[str] = ..., granted_by: _Optional[str] = ..., grant_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., service_name: _Optional[str] = ..., operator_endpoint: _Optional[str] = ..., service_group: _Optional[str] = ..., receives_operator_notifications: _Optional[bool] = ...) -> None: ...

class SetOperatorNotificationRecipientRequest(_message.Message):
    __slots__ = ("service_account_id", "receives")
    SERVICE_ACCOUNT_ID_FIELD_NUMBER: _ClassVar[int]
    RECEIVES_FIELD_NUMBER: _ClassVar[int]
    service_account_id: str
    receives: bool
    def __init__(self, service_account_id: _Optional[str] = ..., receives: _Optional[bool] = ...) -> None: ...

class SetOperatorNotificationRecipientResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class GetTrustedSystemServiceByNameRequest(_message.Message):
    __slots__ = ("service_name",)
    SERVICE_NAME_FIELD_NUMBER: _ClassVar[int]
    service_name: str
    def __init__(self, service_name: _Optional[str] = ...) -> None: ...

class ListTrustedSystemServicesResponse(_message.Message):
    __slots__ = ("trusted_system_services", "next_page_token")
    TRUSTED_SYSTEM_SERVICES_FIELD_NUMBER: _ClassVar[int]
    NEXT_PAGE_TOKEN_FIELD_NUMBER: _ClassVar[int]
    trusted_system_services: _containers.RepeatedCompositeFieldContainer[TrustedSystemService]
    next_page_token: str
    def __init__(self, trusted_system_services: _Optional[_Iterable[_Union[TrustedSystemService, _Mapping]]] = ..., next_page_token: _Optional[str] = ...) -> None: ...

class GrantProjectAdminRoleRequest(_message.Message):
    __slots__ = ("project_id", "principal")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    PRINCIPAL_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    principal: _common_pb2.Principal
    def __init__(self, project_id: _Optional[str] = ..., principal: _Optional[_Union[_common_pb2.Principal, _Mapping]] = ...) -> None: ...

class GrantRoleToProjectAgentRequest(_message.Message):
    __slots__ = ("project_id", "role_name")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ROLE_NAME_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    role_name: str
    def __init__(self, project_id: _Optional[str] = ..., role_name: _Optional[str] = ...) -> None: ...

class GrantRoleToServiceGroupRequest(_message.Message):
    __slots__ = ("project_id", "role_name")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ROLE_NAME_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    role_name: str
    def __init__(self, project_id: _Optional[str] = ..., role_name: _Optional[str] = ...) -> None: ...

class CheckClusterTokenTrustRequest(_message.Message):
    __slots__ = ("token",)
    TOKEN_FIELD_NUMBER: _ClassVar[int]
    token: str
    def __init__(self, token: _Optional[str] = ...) -> None: ...

class CheckClusterTokenTrustResponse(_message.Message):
    __slots__ = ("cluster_id", "subject")
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    SUBJECT_FIELD_NUMBER: _ClassVar[int]
    cluster_id: str
    subject: str
    def __init__(self, cluster_id: _Optional[str] = ..., subject: _Optional[str] = ...) -> None: ...

class ResolveProjectAgentRequest(_message.Message):
    __slots__ = ("token",)
    TOKEN_FIELD_NUMBER: _ClassVar[int]
    token: str
    def __init__(self, token: _Optional[str] = ...) -> None: ...

class ResolveProjectAgentResponse(_message.Message):
    __slots__ = ("principal", "project_id", "cluster_id", "namespace", "service_account")
    PRINCIPAL_FIELD_NUMBER: _ClassVar[int]
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    NAMESPACE_FIELD_NUMBER: _ClassVar[int]
    SERVICE_ACCOUNT_FIELD_NUMBER: _ClassVar[int]
    principal: str
    project_id: str
    cluster_id: str
    namespace: str
    service_account: str
    def __init__(self, principal: _Optional[str] = ..., project_id: _Optional[str] = ..., cluster_id: _Optional[str] = ..., namespace: _Optional[str] = ..., service_account: _Optional[str] = ...) -> None: ...

class IdentityProvider(_message.Message):
    __slots__ = ("identity_provider_id", "type", "display_name", "issuer", "base_url", "client_id", "scopes", "enabled", "source", "create_time", "update_time", "client_secret", "etag")
    IDENTITY_PROVIDER_ID_FIELD_NUMBER: _ClassVar[int]
    TYPE_FIELD_NUMBER: _ClassVar[int]
    DISPLAY_NAME_FIELD_NUMBER: _ClassVar[int]
    ISSUER_FIELD_NUMBER: _ClassVar[int]
    BASE_URL_FIELD_NUMBER: _ClassVar[int]
    CLIENT_ID_FIELD_NUMBER: _ClassVar[int]
    SCOPES_FIELD_NUMBER: _ClassVar[int]
    ENABLED_FIELD_NUMBER: _ClassVar[int]
    SOURCE_FIELD_NUMBER: _ClassVar[int]
    CREATE_TIME_FIELD_NUMBER: _ClassVar[int]
    UPDATE_TIME_FIELD_NUMBER: _ClassVar[int]
    CLIENT_SECRET_FIELD_NUMBER: _ClassVar[int]
    ETAG_FIELD_NUMBER: _ClassVar[int]
    identity_provider_id: str
    type: str
    display_name: str
    issuer: str
    base_url: str
    client_id: str
    scopes: _containers.RepeatedScalarFieldContainer[str]
    enabled: bool
    source: str
    create_time: _timestamp_pb2.Timestamp
    update_time: _timestamp_pb2.Timestamp
    client_secret: str
    etag: str
    def __init__(self, identity_provider_id: _Optional[str] = ..., type: _Optional[str] = ..., display_name: _Optional[str] = ..., issuer: _Optional[str] = ..., base_url: _Optional[str] = ..., client_id: _Optional[str] = ..., scopes: _Optional[_Iterable[str]] = ..., enabled: _Optional[bool] = ..., source: _Optional[str] = ..., create_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., update_time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., client_secret: _Optional[str] = ..., etag: _Optional[str] = ...) -> None: ...

class CreateIdentityProviderRequest(_message.Message):
    __slots__ = ("identity_provider_id", "type", "display_name", "issuer", "base_url", "client_id", "client_secret", "scopes", "enabled")
    IDENTITY_PROVIDER_ID_FIELD_NUMBER: _ClassVar[int]
    TYPE_FIELD_NUMBER: _ClassVar[int]
    DISPLAY_NAME_FIELD_NUMBER: _ClassVar[int]
    ISSUER_FIELD_NUMBER: _ClassVar[int]
    BASE_URL_FIELD_NUMBER: _ClassVar[int]
    CLIENT_ID_FIELD_NUMBER: _ClassVar[int]
    CLIENT_SECRET_FIELD_NUMBER: _ClassVar[int]
    SCOPES_FIELD_NUMBER: _ClassVar[int]
    ENABLED_FIELD_NUMBER: _ClassVar[int]
    identity_provider_id: str
    type: str
    display_name: str
    issuer: str
    base_url: str
    client_id: str
    client_secret: str
    scopes: _containers.RepeatedScalarFieldContainer[str]
    enabled: bool
    def __init__(self, identity_provider_id: _Optional[str] = ..., type: _Optional[str] = ..., display_name: _Optional[str] = ..., issuer: _Optional[str] = ..., base_url: _Optional[str] = ..., client_id: _Optional[str] = ..., client_secret: _Optional[str] = ..., scopes: _Optional[_Iterable[str]] = ..., enabled: _Optional[bool] = ...) -> None: ...

class UpdateIdentityProviderRequest(_message.Message):
    __slots__ = ("identity_provider_id", "resource", "update_mask")
    IDENTITY_PROVIDER_ID_FIELD_NUMBER: _ClassVar[int]
    RESOURCE_FIELD_NUMBER: _ClassVar[int]
    UPDATE_MASK_FIELD_NUMBER: _ClassVar[int]
    identity_provider_id: str
    resource: IdentityProvider
    update_mask: _field_mask_pb2.FieldMask
    def __init__(self, identity_provider_id: _Optional[str] = ..., resource: _Optional[_Union[IdentityProvider, _Mapping]] = ..., update_mask: _Optional[_Union[_field_mask_pb2.FieldMask, _Mapping]] = ...) -> None: ...

class SetIdentityProviderEnabledRequest(_message.Message):
    __slots__ = ("identity_provider_id", "enabled")
    IDENTITY_PROVIDER_ID_FIELD_NUMBER: _ClassVar[int]
    ENABLED_FIELD_NUMBER: _ClassVar[int]
    identity_provider_id: str
    enabled: bool
    def __init__(self, identity_provider_id: _Optional[str] = ..., enabled: _Optional[bool] = ...) -> None: ...

class DeleteIdentityProviderRequest(_message.Message):
    __slots__ = ("identity_provider_id",)
    IDENTITY_PROVIDER_ID_FIELD_NUMBER: _ClassVar[int]
    identity_provider_id: str
    def __init__(self, identity_provider_id: _Optional[str] = ...) -> None: ...

class DeleteIdentityProviderResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListIdentityProvidersRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListIdentityProvidersResponse(_message.Message):
    __slots__ = ("providers",)
    PROVIDERS_FIELD_NUMBER: _ClassVar[int]
    providers: _containers.RepeatedCompositeFieldContainer[IdentityProvider]
    def __init__(self, providers: _Optional[_Iterable[_Union[IdentityProvider, _Mapping]]] = ...) -> None: ...

class UserMcpClient(_message.Message):
    __slots__ = ("user_id", "client_id")
    USER_ID_FIELD_NUMBER: _ClassVar[int]
    CLIENT_ID_FIELD_NUMBER: _ClassVar[int]
    user_id: str
    client_id: str
    def __init__(self, user_id: _Optional[str] = ..., client_id: _Optional[str] = ...) -> None: ...

class CheckRevokedMcpClientsRequest(_message.Message):
    __slots__ = ("clients",)
    CLIENTS_FIELD_NUMBER: _ClassVar[int]
    clients: _containers.RepeatedCompositeFieldContainer[UserMcpClient]
    def __init__(self, clients: _Optional[_Iterable[_Union[UserMcpClient, _Mapping]]] = ...) -> None: ...

class CheckRevokedMcpClientsResponse(_message.Message):
    __slots__ = ("revoked",)
    REVOKED_FIELD_NUMBER: _ClassVar[int]
    revoked: _containers.RepeatedCompositeFieldContainer[UserMcpClient]
    def __init__(self, revoked: _Optional[_Iterable[_Union[UserMcpClient, _Mapping]]] = ...) -> None: ...

class CheckUserRequest(_message.Message):
    __slots__ = ("principal_id",)
    PRINCIPAL_ID_FIELD_NUMBER: _ClassVar[int]
    principal_id: str
    def __init__(self, principal_id: _Optional[str] = ...) -> None: ...

class CheckUserResponse(_message.Message):
    __slots__ = ("is_user",)
    IS_USER_FIELD_NUMBER: _ClassVar[int]
    is_user: bool
    def __init__(self, is_user: _Optional[bool] = ...) -> None: ...

class GetAppliedProjectServicesRequest(_message.Message):
    __slots__ = ("project_id",)
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    def __init__(self, project_id: _Optional[str] = ...) -> None: ...

class GetAppliedProjectServicesResponse(_message.Message):
    __slots__ = ("found", "services_version")
    FOUND_FIELD_NUMBER: _ClassVar[int]
    SERVICES_VERSION_FIELD_NUMBER: _ClassVar[int]
    found: bool
    services_version: int
    def __init__(self, found: _Optional[bool] = ..., services_version: _Optional[int] = ...) -> None: ...
