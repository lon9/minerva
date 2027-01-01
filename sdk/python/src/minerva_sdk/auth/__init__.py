"""Authentication: Client Credentials, Workload Identity, device flow and credential resolution."""

from .clientcredentials import (
    EXPIRY_DELTA,
    GATEWAY_AUDIENCE,
    ServiceAccountConfig,
    ServiceAccountTokenSource,
    get_service_account_token,
)
from .credentials import Credentials, Store, default_credentials_path
from .deviceflow import DeviceAuthorization, DeviceFlowConfig, start_device_login, wait_for_device_login
from .oauth import OAuthToken
from .resolver import ENV_SERVICE_ACCOUNT_CLIENT_ID, ENV_SERVICE_ACCOUNT_CLIENT_SECRET, Resolver
from .workloadidentity import (
    DEFAULT_WORKLOAD_IDENTITY_TOKEN_PATH,
    ProjectedTokenNotRotatedError,
    WorkloadIdentity,
)

__all__ = [
    "DEFAULT_WORKLOAD_IDENTITY_TOKEN_PATH",
    "ENV_SERVICE_ACCOUNT_CLIENT_ID",
    "ENV_SERVICE_ACCOUNT_CLIENT_SECRET",
    "EXPIRY_DELTA",
    "GATEWAY_AUDIENCE",
    "Credentials",
    "DeviceAuthorization",
    "DeviceFlowConfig",
    "OAuthToken",
    "ProjectedTokenNotRotatedError",
    "Resolver",
    "ServiceAccountConfig",
    "ServiceAccountTokenSource",
    "Store",
    "WorkloadIdentity",
    "default_credentials_path",
    "get_service_account_token",
    "start_device_login",
    "wait_for_device_login",
]
