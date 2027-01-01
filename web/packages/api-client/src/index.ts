export type { ApiClients, CreateApiClientsOptions, OperatorApiClients } from "./client.js";
export { createApiClients, createOperatorApiClients, createTransport } from "./client.js";
export { getErrorMessage, getTraceId, isPermissionDenied } from "./errors.js";
export { followBuildLogs, followWorkloadLogs } from "./follow.js";
export { AiOperatorService } from "./gen/paas/ai/v1/ai_operator_pb.js";
export * from "./gen/paas/ai/v1/ai_pb.js";
export { AiService } from "./gen/paas/ai/v1/ai_pb.js";
export * from "./gen/paas/application/v1/application_pb.js";
export { ApplicationService } from "./gen/paas/application/v1/application_pb.js";
export * from "./gen/paas/application/v1/application_platform_admin_pb.js";
export { ApplicationPlatformAdminService } from "./gen/paas/application/v1/application_platform_admin_pb.js";
export * from "./gen/paas/application/v1/git_credential_pb.js";
export { GitCredentialService } from "./gen/paas/application/v1/git_credential_pb.js";
export * from "./gen/paas/application/v1/github_app_pb.js";
export { GitHubAppService } from "./gen/paas/application/v1/github_app_pb.js";
export type { Job, JobRun } from "./gen/paas/application/v1/job_pb.js";
export { JobConcurrencyPolicy, JobRunTrigger, JobService } from "./gen/paas/application/v1/job_pb.js";
export type { Volume, VolumeMount } from "./gen/paas/application/v1/volume_pb.js";
export { VolumeAccessMode, VolumeService } from "./gen/paas/application/v1/volume_pb.js";
export * from "./gen/paas/audit/v1/audit_pb.js";
export { AuditService } from "./gen/paas/audit/v1/audit_pb.js";
export * from "./gen/paas/audit/v1/audit_platform_pb.js";
export { AuditPlatformAdminService } from "./gen/paas/audit/v1/audit_platform_pb.js";
export * from "./gen/paas/build/v1/build_pb.js";
export { BuildService } from "./gen/paas/build/v1/build_pb.js";
export * from "./gen/paas/common/v1/status_pb.js";
export * from "./gen/paas/config/v1/config_pb.js";
export { ConfigService } from "./gen/paas/config/v1/config_pb.js";
// Both services define GetUsage*; the Database one is the one the web apps use.
export type { GetUsageRequest } from "./gen/paas/database/v1/database_pb.js";
export * from "./gen/paas/database/v1/database_pb.js";
export { DatabaseService, GetUsageRequestSchema } from "./gen/paas/database/v1/database_pb.js";
export * from "./gen/paas/database/v1/database_platform_admin_pb.js";
export { DatabasePlatformAdminService } from "./gen/paas/database/v1/database_platform_admin_pb.js";
export * from "./gen/paas/function/v1/function_pb.js";
export { FunctionService } from "./gen/paas/function/v1/function_pb.js";
export * from "./gen/paas/iam/v1/common_pb.js";
export * from "./gen/paas/iam/v1/iam_admin_pb.js";
export { IamAdminService } from "./gen/paas/iam/v1/iam_admin_pb.js";
export * from "./gen/paas/iam/v1/iam_authz_pb.js";
export { IamAuthzService } from "./gen/paas/iam/v1/iam_authz_pb.js";
export * from "./gen/paas/iam/v1/iam_platform_admin_pb.js";
export { IamPlatformAdminService } from "./gen/paas/iam/v1/iam_platform_admin_pb.js";
// KV shares ConnectionInfo and GetConnectionInfoRequest with Database, so only the KV-named types are
// re-exported, plus its ConnectionInfo under the KV name.
export type {
  ConnectionInfo as KVConnectionInfo,
  CreateKVStoreRequest,
  DeleteKVStoreRequest,
  DeleteKVStoreResponse,
  GetKVStoreRequest,
  KVCredentials,
  KVEndpoint,
  KVStatus,
  KVStore,
  ListKVStoresRequest,
  ListKVStoresResponse,
  ReadKVCredentialsRequest,
  RotateKVCredentialsRequest,
  RotateKVCredentialsResponse,
  StartKVStoreRequest,
  StopKVStoreRequest,
  UpdateKVStoreRequest,
} from "./gen/paas/kv/v1/kv_pb.js";
export { KVEvictionPolicy, KVPlan, KVService } from "./gen/paas/kv/v1/kv_pb.js";
export * from "./gen/paas/manifest/v1/manifest_pb.js";
export * from "./gen/paas/manifest/v1/manifest_platform_pb.js";
export { ManifestPlatformAdminService } from "./gen/paas/manifest/v1/manifest_platform_pb.js";
export * from "./gen/paas/metering/v1/metering_pb.js";
export { MeteringService } from "./gen/paas/metering/v1/metering_pb.js";
export * from "./gen/paas/metering/v1/metering_platform_admin_pb.js";
export { MeteringPlatformAdminService } from "./gen/paas/metering/v1/metering_platform_admin_pb.js";
export * from "./gen/paas/notification/v1/notification_common_pb.js";
export * from "./gen/paas/notification/v1/notification_destination_pb.js";
export * from "./gen/paas/notification/v1/notification_pb.js";
export { NotificationService } from "./gen/paas/notification/v1/notification_pb.js";
export { NotificationPlatformAdminService } from "./gen/paas/notification/v1/notification_platform_pb.js";
export * from "./gen/paas/organization/v1/organization_pb.js";
export { OrganizationService } from "./gen/paas/organization/v1/organization_pb.js";
export * from "./gen/paas/project/v1/project_pb.js";
export { ProjectService } from "./gen/paas/project/v1/project_pb.js";
export * from "./gen/paas/project/v1/project_platform_pb.js";
export { ProjectPlatformAdminService } from "./gen/paas/project/v1/project_platform_pb.js";
// Pub/Sub, Routing and Storage each define GetLimits*; callers pass plain objects, so one set stands for all.
export type { GetLimitsRequest, GetLimitsResponse } from "./gen/paas/pubsub/v1/pubsub_pb.js";
export * from "./gen/paas/pubsub/v1/pubsub_pb.js";
export { GetLimitsRequestSchema, GetLimitsResponseSchema, PubSubService } from "./gen/paas/pubsub/v1/pubsub_pb.js";
export * from "./gen/paas/registry/v1/registry_pb.js";
export { RegistryService } from "./gen/paas/registry/v1/registry_pb.js";
export * from "./gen/paas/release/v1/release_pb.js";
export { ReleaseService } from "./gen/paas/release/v1/release_pb.js";
export * from "./gen/paas/routing/v1/routing_pb.js";
export { RoutingService } from "./gen/paas/routing/v1/routing_pb.js";
export * from "./gen/paas/routing/v1/routing_platform_pb.js";
export { RoutingPlatformAdminService } from "./gen/paas/routing/v1/routing_platform_pb.js";
export type { AccessSecretVersionResponse, Secret, SecretVersion } from "./gen/paas/secret/v1/secret_pb.js";
export { SecretService, SecretVersionState } from "./gen/paas/secret/v1/secret_pb.js";
export type { ServiceDependency, ServiceLifecycleSpec } from "./gen/paas/serviceoperator/v1/service_operator_pb.js";
// PermissionTier also exists in iam_platform_admin_pb (a same-named IAM enum), so only the
// lifecycle-declaration types the Operator Console reads are re-exported here.
export { Enablement, ServiceDependency_Kind } from "./gen/paas/serviceoperator/v1/service_operator_pb.js";
export * from "./gen/paas/storage/v1/storage_pb.js";
export { StorageService } from "./gen/paas/storage/v1/storage_pb.js";
export * from "./gen/paas/workloadobs/v1/workloadobs_pb.js";
export { WorkloadObservabilityService } from "./gen/paas/workloadobs/v1/workloadobs_pb.js";
export type { Workspace } from "./gen/paas/workspace/v1/workspace_pb.js";
export { WorkspaceNetwork, WorkspaceService } from "./gen/paas/workspace/v1/workspace_pb.js";
