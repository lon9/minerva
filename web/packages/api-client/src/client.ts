import { type Client, createClient, type Interceptor, type Transport } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";
import { AiOperatorService } from "./gen/paas/ai/v1/ai_operator_pb.js";
import { AiService } from "./gen/paas/ai/v1/ai_pb.js";
import { ApplicationService } from "./gen/paas/application/v1/application_pb.js";
import { ApplicationPlatformAdminService } from "./gen/paas/application/v1/application_platform_admin_pb.js";
import { GitCredentialService } from "./gen/paas/application/v1/git_credential_pb.js";
import { GitHubAppService } from "./gen/paas/application/v1/github_app_pb.js";
import { JobService } from "./gen/paas/application/v1/job_pb.js";
import { VolumeService } from "./gen/paas/application/v1/volume_pb.js";
import { AuditService } from "./gen/paas/audit/v1/audit_pb.js";
import { AuditPlatformAdminService } from "./gen/paas/audit/v1/audit_platform_pb.js";
import { BuildService } from "./gen/paas/build/v1/build_pb.js";
import { ConfigService } from "./gen/paas/config/v1/config_pb.js";
import { DatabaseService } from "./gen/paas/database/v1/database_pb.js";
import { DatabasePlatformAdminService } from "./gen/paas/database/v1/database_platform_admin_pb.js";
import { FunctionService } from "./gen/paas/function/v1/function_pb.js";
import { IamAdminService } from "./gen/paas/iam/v1/iam_admin_pb.js";
import { IamAuthzService } from "./gen/paas/iam/v1/iam_authz_pb.js";
import { IamPlatformAdminService } from "./gen/paas/iam/v1/iam_platform_admin_pb.js";
import { KVService } from "./gen/paas/kv/v1/kv_pb.js";
import { ManifestService } from "./gen/paas/manifest/v1/manifest_pb.js";
import { ManifestPlatformAdminService } from "./gen/paas/manifest/v1/manifest_platform_pb.js";
import { MeteringService } from "./gen/paas/metering/v1/metering_pb.js";
import { MeteringPlatformAdminService } from "./gen/paas/metering/v1/metering_platform_admin_pb.js";
import { NotificationService } from "./gen/paas/notification/v1/notification_pb.js";
import { NotificationPlatformAdminService } from "./gen/paas/notification/v1/notification_platform_pb.js";
import { OrganizationService } from "./gen/paas/organization/v1/organization_pb.js";
import { ProjectService } from "./gen/paas/project/v1/project_pb.js";
import { ProjectPlatformAdminService } from "./gen/paas/project/v1/project_platform_pb.js";
import { PubSubService } from "./gen/paas/pubsub/v1/pubsub_pb.js";
import { RegistryService } from "./gen/paas/registry/v1/registry_pb.js";
import { ReleaseService } from "./gen/paas/release/v1/release_pb.js";
import { RoutingService } from "./gen/paas/routing/v1/routing_pb.js";
import { RoutingPlatformAdminService } from "./gen/paas/routing/v1/routing_platform_pb.js";
import { SecretService } from "./gen/paas/secret/v1/secret_pb.js";
import { StorageService } from "./gen/paas/storage/v1/storage_pb.js";
import { WorkloadObservabilityService } from "./gen/paas/workloadobs/v1/workloadobs_pb.js";
import { WorkspaceService } from "./gen/paas/workspace/v1/workspace_pb.js";

export interface CreateApiClientsOptions {
  baseUrl: string;
  interceptors?: Interceptor[];
}

export interface ApiClients {
  iamAdmin: Client<typeof IamAdminService>;
  iamAuthz: Client<typeof IamAuthzService>;
  projectAdmin: Client<typeof ProjectService>;
  audit: Client<typeof AuditService>;
  notification: Client<typeof NotificationService>;
  metering: Client<typeof MeteringService>;
  organizationAdmin: Client<typeof OrganizationService>;
  applicationAdmin: Client<typeof ApplicationService>;
  gitCredentialAdmin: Client<typeof GitCredentialService>;
  githubAppAdmin: Client<typeof GitHubAppService>;
  jobAdmin: Client<typeof JobService>;
  volumeAdmin: Client<typeof VolumeService>;
  buildAdmin: Client<typeof BuildService>;
  releaseAdmin: Client<typeof ReleaseService>;
  configAdmin: Client<typeof ConfigService>;
  storageAdmin: Client<typeof StorageService>;
  registryAdmin: Client<typeof RegistryService>;
  workloadObs: Client<typeof WorkloadObservabilityService>;
  routing: Client<typeof RoutingService>;
  functionAdmin: Client<typeof FunctionService>;
  databaseAdmin: Client<typeof DatabaseService>;
  kvAdmin: Client<typeof KVService>;
  workspaceAdmin: Client<typeof WorkspaceService>;
  secretAdmin: Client<typeof SecretService>;
  pubsub: Client<typeof PubSubService>;
  ai: Client<typeof AiService>;
  manifest: Client<typeof ManifestService>;
}

export function createTransport(options: CreateApiClientsOptions): Transport {
  return createConnectTransport({
    baseUrl: options.baseUrl,
    interceptors: options.interceptors,
  });
}

export function createApiClients(transport: Transport): ApiClients {
  return {
    iamAdmin: createClient(IamAdminService, transport),
    iamAuthz: createClient(IamAuthzService, transport),
    projectAdmin: createClient(ProjectService, transport),
    audit: createClient(AuditService, transport),
    notification: createClient(NotificationService, transport),
    metering: createClient(MeteringService, transport),
    organizationAdmin: createClient(OrganizationService, transport),
    applicationAdmin: createClient(ApplicationService, transport),
    gitCredentialAdmin: createClient(GitCredentialService, transport),
    githubAppAdmin: createClient(GitHubAppService, transport),
    jobAdmin: createClient(JobService, transport),
    volumeAdmin: createClient(VolumeService, transport),
    buildAdmin: createClient(BuildService, transport),
    releaseAdmin: createClient(ReleaseService, transport),
    configAdmin: createClient(ConfigService, transport),
    storageAdmin: createClient(StorageService, transport),
    registryAdmin: createClient(RegistryService, transport),
    workloadObs: createClient(WorkloadObservabilityService, transport),
    routing: createClient(RoutingService, transport),
    functionAdmin: createClient(FunctionService, transport),
    databaseAdmin: createClient(DatabaseService, transport),
    kvAdmin: createClient(KVService, transport),
    workspaceAdmin: createClient(WorkspaceService, transport),
    secretAdmin: createClient(SecretService, transport),
    pubsub: createClient(PubSubService, transport),
    ai: createClient(AiService, transport),
    manifest: createClient(ManifestService, transport),
  };
}

// OperatorApiClients is Operator Console's own client set, distinct from
// ApiClients above (Tenant Console): it needs IamPlatformAdminService
// (ADR-0022/ADR-0023's bootstrap/Operator-management/access-request RPCs)
// alongside IamAdminService (GrantOperator's user lookup, design doc 10.6)
// and ProjectService (the project picker, ADR-0023 Decision 4) - but never
// IamAuthzService, which only Tenant-facing CheckPermission callers need.
// auditPlatform (AuditPlatformAdminService) reads internal-scope audit events
// (audit-log-design.md 3.4section) and, like iamPlatformAdmin, is only ever
// exposed on audit-admin's internal-only listener (docs/todo/audit-log-implementation-todo.md
// Phase 4's AuditPlatformAdminService item), never the public one.
// notificationPlatform (NotificationPlatformAdminService) is the same shape
// again: the calling Operator's own notifications, served only from
// notification-admin's internal-only listener (notification-service-design.md
// 7章), never the public one.
export interface OperatorApiClients {
  iamAdmin: Client<typeof IamAdminService>;
  projectAdmin: Client<typeof ProjectService>;
  iamPlatformAdmin: Client<typeof IamPlatformAdminService>;
  // projectPlatformAdmin (ProjectPlatformAdminService) serves the Operator's
  // Project deletion cascade RPCs (ADR-0077 Decision 1), internal-only like
  // iamPlatformAdmin.
  projectPlatformAdmin: Client<typeof ProjectPlatformAdminService>;
  // applicationPlatformAdmin (ApplicationPlatformAdminService) lists CRDs whose
  // Project or Environment no longer exists (ADR-0082), internal-only like
  // projectPlatformAdmin.
  applicationPlatformAdmin: Client<typeof ApplicationPlatformAdminService>;
  auditPlatform: Client<typeof AuditPlatformAdminService>;
  notificationPlatform: Client<typeof NotificationPlatformAdminService>;
  // routingPlatform (RoutingPlatformAdminService) lists custom domains across
  // Projects, force-releases them and manages the hostname blocklist,
  // internal-only like applicationPlatformAdmin.
  routingPlatform: Client<typeof RoutingPlatformAdminService>;
  // databasePlatform (DatabasePlatformAdminService) lists Databases across Projects and force-stops
  // one, internal-only like routingPlatform.
  databasePlatform: Client<typeof DatabasePlatformAdminService>;
  // meteringPlatform (MeteringPlatformAdminService) reads usage across Organizations and Projects,
  // exports it and reports collector health, internal-only like databasePlatform.
  meteringPlatform: Client<typeof MeteringPlatformAdminService>;
  // manifestPlatform (ManifestPlatformAdminService) manages the common manifest templates,
  // internal-only like routingPlatform.
  manifestPlatform: Client<typeof ManifestPlatformAdminService>;
  // aiOperator (AiOperatorService) manages the Operator's single LLM credential. It is served only
  // from the internal-only entrypoint (ai-operator-routers.yml), like routingPlatform.
  aiOperator: Client<typeof AiOperatorService>;
}

// createOperatorApiClients takes two transports because IamPlatformAdminService
// and AuditPlatformAdminService live on a separate network boundary from
// IamAdminService/ProjectService (ADR-0022: internal-only entrypoint, never
// the public one) - publicTransport and platformTransport are expected to
// point at different base URLs.
export function createOperatorApiClients(publicTransport: Transport, platformTransport: Transport): OperatorApiClients {
  return {
    iamAdmin: createClient(IamAdminService, publicTransport),
    projectAdmin: createClient(ProjectService, publicTransport),
    iamPlatformAdmin: createClient(IamPlatformAdminService, platformTransport),
    projectPlatformAdmin: createClient(ProjectPlatformAdminService, platformTransport),
    applicationPlatformAdmin: createClient(ApplicationPlatformAdminService, platformTransport),
    auditPlatform: createClient(AuditPlatformAdminService, platformTransport),
    notificationPlatform: createClient(NotificationPlatformAdminService, platformTransport),
    routingPlatform: createClient(RoutingPlatformAdminService, platformTransport),
    databasePlatform: createClient(DatabasePlatformAdminService, platformTransport),
    meteringPlatform: createClient(MeteringPlatformAdminService, platformTransport),
    manifestPlatform: createClient(ManifestPlatformAdminService, platformTransport),
    aiOperator: createClient(AiOperatorService, platformTransport),
  };
}
