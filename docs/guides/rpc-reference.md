# RPC reference (authentication, authorization and CLI/SDK/MCP implementation status)

Lists all gRPC/Connect RPCs defined in `proto/paas/**` (**376 RPCs / 49 services**) by service, with each RPC's **authorization method** and **availability in the SDK / CLI / MCP**.

- As of: the generated parts were produced on 2026-12-09 (`feat/secret-service`, `97aa50fa`). "Findings" describes the state on 2026-10-31, and its counts do not include later additions
- Scope: **CLI / SDK / MCP only**. Use from the Web Console (`web/console`, `web/operator-console`) was not surveyed.
- Implementation progress (phases, TODOs) is authoritative in each service's `*-implementation-todo.md`. This document is a snapshot of "what is in the code now" and its generated parts are not edited by hand (see "Regenerating" at the end).

## How to read

| Column | Meaning |
|---|---|
| RPC | RPC name in proto. The kind is noted for streaming |
| Authorization | The check the handler actually calls (terms are in "How authentication and authorization work" below) |
| SDK | Public method of `sdk/go/<pkg>` (`pkg.Method`). `—` means no wrapper. Tenant APIs go through the tenant `paas.Client`, Platform Admin APIs through the operator `operator.Client` (`sdk/go/operator`) |
| CLI | Tenant APIs use `minerva`, Platform Admin APIs use `minerva-operator`. The binary name is written in the cell only when it is reachable from an unexpected binary |
| MCP | Whether it is exposed as an MCP tool (tool name). Tenant APIs are on the Tenant listener, Platform Admin APIs on the Operator listener (the Operator listener also exposes tenant tools). `⚠` marks a destructive operation that asks for confirmation before running |

The tenant / operator split follows directly from the category (`tenant` RPCs are only in the tenant SDK, CLI and MCP; `platform` ones only in the operator's; no exceptions). Table headings change with the category.

There are three categories.

- **Tenant API**: used by tenants through the public Gateway. Normally CLI, SDK and MCP are all available.
- **Platform Admin API**: `*PlatformAdminService`. For Operators and trusted system services, reachable only from the internal entry point.
- **Internal service-to-service API**: called between services, by the Node Agent and by workloads. Human-facing CLI/SDK/MCP is generally unnecessary, so these are not counted as gaps in the totals.

## How authentication and authorization work

**Authentication** happens in front of the services, not in the services themselves.

- **Traefik ForwardAuth** (ADR-0002): verifies the access token issued by Hydra and forwards the request with `X-Minerva-Principal-*` headers (principal, `is_operator`, `trusted_system_service`, `service_name`). Traefik strips headers of the same name sent by clients (ADR-0049). Each service trusts only these headers, through `pkg/caller`.
- **Ingest-only path** (audit log and notification ingest): does not go through Traefik; the service verifies a JWT with a dedicated audience locally (ADR-0050).
- **Workloads**: IAM verifies the projected ServiceAccount token and exchanges it for an access token.

**Authorization** is of four kinds depending on the nature of the RPC.

| Notation | Meaning |
|---|---|
| IAM permission `key` | Project-scoped permission. `permcheck.Require` calls IAM Authz's `CheckPermission`. Denied if Authz is unreachable or errors (fail-closed). Permission keys are loaded with `seed-iam-permissions` |
| Operator | Decided by the `is_operator` claim alone. No query to IAM (ADR-0022/0023) |
| Trusted system service | Decided by the `trusted_system_service` claim alone. Only SAs registered in the registry have it |
| Operator or trusted system service | Either of the above |

Anything else uses its own method, written in the "Authorization" column of the tables (Organization membership, only the caller themselves, ingest JWT and so on).

> Note: permission keys are picked up mechanically as "the first check visible from the handler". Where the check varies with the request (`GetStorageCredentials` checks several, one per requested access), they are listed together.

## Implementation status summary

<!-- BEGIN GENERATED:summary -->
Of all 376 RPCs: SDK 330, CLI 312, MCP 304.

| Category | Service | RPC | SDK | CLI | MCP |
|---|---|--:|--:|--:|--:|
| Tenant API | AI | 13 | 12 | 11 | 5 |
| Tenant API | Application | 31 | 31 | 31 | 30 |
| Tenant API | Audit Log | 5 | 5 | 5 | 5 |
| Tenant API | Build | 7 | 7 | 6 | 6 |
| Tenant API | Config | 4 | 4 | 4 | 4 |
| Tenant API | Database | 15 | 15 | 15 | 15 |
| Tenant API | Workspace | 10 | 10 | 10 | 10 |
| Tenant API | Function | 12 | 12 | 11 | 12 |
| Tenant API | IAM | 32 | 32 | 31 | 24 |
| Tenant API | KV | 10 | 10 | 10 | 10 |
| Tenant API | Manifest | 9 | 0 | 0 | 9 |
| Tenant API | Metering | 3 | 3 | 3 | 3 |
| Tenant API | Notification | 11 | 11 | 11 | 4 |
| Tenant API | Organization | 6 | 6 | 6 | 5 |
| Tenant API | Project | 20 | 20 | 20 | 20 |
| Tenant API | Pub/Sub | 16 | 16 | 16 | 16 |
| Tenant API | Registry | 4 | 4 | 4 | 4 |
| Tenant API | Release | 5 | 5 | 5 | 5 |
| Tenant API | Routing | 7 | 7 | 6 | 7 |
| Tenant API | Secret | 12 | 12 | 12 | 10 |
| Tenant API | Storage | 11 | 11 | 10 | 11 |
| Tenant API | Workload Observability | 3 | 3 | 3 | 2 |
| **Tenant API total** | | **246** | **236** | **230** | **217** |
| Platform Admin API | AI | 6 | 6 | 6 | 0 |
| Platform Admin API | Application | 1 | 1 | 1 | 1 |
| Platform Admin API | Audit Log | 3 | 3 | 2 | 0 |
| Platform Admin API | Database | 2 | 2 | 2 | 2 |
| Platform Admin API | Function | 1 | 1 | 1 | 1 |
| Platform Admin API | IAM | 40 | 38 | 32 | 39 |
| Platform Admin API | Manifest | 5 | 0 | 0 | 5 |
| Platform Admin API | Metering | 4 | 4 | 4 | 3 |
| Platform Admin API | Notification | 10 | 4 | 4 | 3 |
| Platform Admin API | Organization | 4 | 4 | 4 | 4 |
| Platform Admin API | Project | 19 | 16 | 15 | 18 |
| Platform Admin API | Pub/Sub | 3 | 3 | 3 | 3 |
| Platform Admin API | Routing | 5 | 5 | 5 | 5 |
| Platform Admin API | Storage | 4 | 4 | 3 | 3 |
| **Platform Admin API total** | | **107** | **91** | **82** | **87** |
| Internal service-to-service API | Application | 6 | 0 | 0 | 0 |
| Internal service-to-service API | Audit Log | 1 | 0 | 0 | 0 |
| Internal service-to-service API | Function | 1 | 0 | 0 | 0 |
| Internal service-to-service API | IAM | 5 | 3 | 0 | 0 |
| Internal service-to-service API | Metering | 3 | 0 | 0 | 0 |
| Internal service-to-service API | Notification | 1 | 0 | 0 | 0 |
| Internal service-to-service API | Secret | 1 | 0 | 0 | 0 |
| Internal service-to-service API | ServiceOperator (common) | 5 | 0 | 0 | 0 |
| **Internal service-to-service API total** | | **23** | **3** | **0** | **0** |
<!-- END GENERATED:summary -->

## Findings (gaps and points to note)

### Needs action

None. The following three were resolved on 2026-10-24 (kept as history).

1. **Implemented `FunctionPlatformAdminService.ListFunctionsAcrossProjects`** (previously the server did not implement it, so the Operator MCP tool could not call it). `services/function/platform_admin_server.go`. Returns the Functions of all workload clusters, paged in order of cluster, Namespace and name; if any cluster is unreachable it returns an error rather than a partial list. Registered on the internal listener of `cmd/function-admin`. Production Traefik never had a router for Function, including `FunctionPlatformService`, so one was added only to the local `deploy/dev/traefik/local/function-platform-routers.yml`.
2. **Added SDK and CLI for IAM access requests and the permission catalog.** `ListPermissions`, `ListAccessRequests`, `ApproveAccessRequest` and `RejectAccessRequest` are available as `iam.*` (SDK) and `minerva iam permissions list`, `minerva iam access-requests list|approve|reject` (CLI). Not exposed in MCP (see 6 below). `FunctionService.InvokeFunction` **deliberately has no SDK, CLI or MCP**: it is only for trial runs in the Web Console, and on the CLI `minerva functions invoke` calls the public URL directly (ADR-0113 Decision 5; MCP exposure is a separate decision).
3. **Added SDK and CLI for the 3 RPCs that existed only in MCP.** `project.UndeleteProject`, `project.GetEnvironment`, `project.ListAvailableServices` (SDK) and `minerva project undelete`, `minerva project environments get`, `minerva project services available` (CLI).

### Worth checking

4. **Resolved (2026-10-24)**: added SDK (`sdk/go/*platform`, `platformadmin`) and CLI for the 29 Platform Admin RPCs that Operators could call but `minerva-operator` could not. The SDK of `RegisterPermission` gained a `tier` argument.
5. **Also added SDK, CLI and MCP for the 12 RPCs dedicated to trusted system services** (Organization 4, Storage 3, Pub/Sub 2, Project 1, IAM 2). The server-side guard requires the `trusted_system_service` claim, so calling them with a human Operator's credentials is rejected. Use the credentials of a registered trusted system service (stated in each command's Long help and MCP tool description). The Operator listener passes the connecting client's bearer token downstream as it is, so connecting with a trusted system service's token makes them usable from MCP too.
6. **Widened the MCP exposure of tenant RPCs.** `NotificationService`'s ListNotifications, GetUnreadCount, MarkAsRead and MarkAllAsRead, and 9 RPCs of `IamAdminService` (AccessRequest approve/reject and RotateServiceAccountKey with ⚠ confirmation). Because MCP cannot handle streaming, `NotificationService.WatchNotifications` and `GetWorkloadLogs` cannot be exposed, and `InvokeFunction` stays excluded as decided in ADR-0113.
7. **Raised the Platform Admin tools of the Operator MCP from 6 to 64.** Only the 2 streaming RPCs are not exposed.
   - The 2 streaming RPCs (`MeteringPlatformAdminService.ExportUsage`, `NotificationPlatformAdminService.WatchNotifications`): MCP cannot handle server streams.
   
   Of the 32 newly added, 17 (permission grants, returning secrets, changes to the trusted service registry, abuse handling, IdP registration/update and so on) require confirmation before running, marked ⚠ (`destructive` + `confirm_field`). Access control is left to the server-side guards and the client-side tool permission settings (allow / deny / ask); MCP does not hide them. RPCs that return secrets (`CreateInternalServiceAccount`, `RotateServiceAccountSecret`, `GetSystemBucketCredentials`) are not withheld, like the tenant-side `ReadDatabaseCredentials`, but confirmed with ⚠. The login IdP `CreateIdentityProvider` and `UpdateIdentityProvider` take `client_secret` as **input**, so the secret ends up in the LLM context and conversation logs (also stated in the tool descriptions). With `minerva-operator identity-providers create|update --client-secret-file` the secret does not pass through the LLM. The list of internal entry points called is in `cmd/mcp-adapter/platform_admin_routing.go`.
   Non-destructive MCP tools all get `ReadOnlyHint=true` (a protomcp convention; tenant `create_*` tools too). So non-destructive write tools are also shown as read-only.

### Authorization points to note

8. **None of the 66 Platform Admin APIs calls IAM's `CheckPermission`** (65 are decided by claims, plus `WhoAmI`, which is only for the caller themselves). Both `is_operator` and `trusted_system_service` depend on the same trust boundary (Traefik's internal entry point + header stripping). This assumes the internal entry point is never leaked to the public side.
9. **The 4 RPCs of `IamAuthzService` do not check the caller.** By design (ADR-0012) services call them over the Node Agent's UDS or directly over gRPC, and the network boundary is the only protection.
10. **There are 2 tenant RPCs with authentication only and no authorization**: `IamAdminService.ListPermissions` (viewing the permission catalog) and `OrganizationService.CreateOrganization` (anyone can create one, and the creator becomes the owner).
11. **Built-in roles can be viewed without a permission check.** `GetRole` and `ListRoles` (with no `project_id`) return built-in roles that belong to no project with authentication only. `UpdateCustomRole` and `DeleteCustomRole` pass the check, but the service layer rejects them with `ErrRoleNotCustom`.
12. **The guard of `ServiceOperatorService` differs by RPC.** `DescribeCatalog` allows Operator or trusted system service in all services. The other 3 RPCs (`OnProjectServiceEnabled` and so on) are trusted system service only.

<!-- BEGIN GENERATED:tables -->
## Tenant API

For tenants. Through the public Gateway.

### AI — `AiService` (13)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateAiCredential` | IAM permission `ai.credentials.create` for PROJECT scope; Organization owner for ORGANIZATION scope (decided in the service layer) | `ai.CreateCredential` | ✅ | — |
| `UpdateAiCredential` | IAM permission `ai.credentials.update` for PROJECT scope; Organization owner for ORGANIZATION scope (decided in the service layer) | `ai.UpdateCredential` | ✅ | — |
| `DeleteAiCredential` | IAM permission `ai.credentials.delete` for PROJECT scope; Organization owner for ORGANIZATION scope (decided in the service layer) | `ai.DeleteCredential` | ✅ | — |
| `SetAiCredentialEnabled` | IAM permission `ai.credentials.update` for PROJECT scope; Organization owner for ORGANIZATION scope (decided in the service layer) | `ai.SetCredentialEnabled` | ✅ | — |
| `GetAiCredential` | IAM permission `ai.credentials.read` for PROJECT scope; Organization owner for ORGANIZATION scope (decided in the service layer) | `ai.GetCredential` | ✅ | — |
| `ListAiCredentials` | IAM permission `ai.credentials.read` for PROJECT scope; Organization owner for ORGANIZATION scope (decided in the service layer) | `ai.ListCredentials` | ✅ | — |
| `VerifyAiCredential` | IAM permission `ai.credentials.update` for PROJECT scope; Organization owner for ORGANIZATION scope (decided in the service layer) | `ai.VerifyCredential` | ✅ | — |
| `GetEffectiveAiCredential` | IAM permission `ai.models.use` | `ai.GetEffectiveCredential` | ✅ | ✅ `ai_get_effective_ai_credential` |
| `GetAiUsage` | IAM permission `ai.usage.read` | `ai.GetUsage` | ✅ | ✅ `ai_get_ai_usage` |
| `AnalyzeFailure` | IAM permission `ai.models.use` | `ai.AnalyzeFailure` | ✅ | ✅ `ai_analyze_failure` |
| `Chat` (server stream) | IAM permission `ai.models.use` | `ai.Chat` | — | — |
| `DesignArchitecture` | IAM permission `ai.models.use` | `ai.DesignArchitecture` | ✅ | ✅ `ai_design_architecture` |
| `GetAiRun` | IAM permission `ai.models.use` | — | — | ✅ `ai_get_ai_run` |

### Application — `ApplicationService` (10)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateApplication` | IAM permission `application.applications.create` | `application.CreateApplication` | ✅ | ✅ `application_create_application` |
| `GetApplication` | IAM permission `application.applications.read` | `application.GetApplication`<br>`application.WaitApplication` | ✅ | ✅ `application_get_application` |
| `ListApplications` | IAM permission `application.applications.read` | `application.ListApplications` | ✅ | ✅ `application_list_applications` |
| `UpdateApplication` | IAM permission `application.applications.update` | `application.UpdateApplication` | ✅ | ✅ `application_update_application` |
| `RotateWebhookSecret` | IAM permission `application.applications.update` | `application.RotateWebhookSecret` | ✅ | — |
| `SetAutoActivate` | IAM permission `application.applications.update` | `application.SetAutoActivate` | ✅ | ✅ `application_set_auto_activate` |
| `GetAutoActivate` | IAM permission `application.applications.read` | `application.GetAutoActivate` | ✅ | ✅ `application_get_auto_activate` |
| `SuspendApplication` | IAM permission `application.applications.update` | `application.SuspendApplication` | ✅ | ✅ `application_suspend_application` |
| `ResumeApplication` | IAM permission `application.applications.update` | `application.ResumeApplication` | ✅ | ✅ `application_resume_application` |
| `DeleteApplication` | IAM permission `application.applications.delete` | `application.DeleteApplication` | ✅ | ✅ `application_delete_application` ⚠ |

### Application — `GitCredentialService` (4)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateGitCredential` | IAM permission `application.gitcredentials.create` | `application.CreateGitCredential` | ✅ | ✅ `git_credential_create_git_credential` |
| `GetGitCredential` | IAM permission `application.gitcredentials.read` | `application.GetGitCredential` | ✅ | ✅ `git_credential_get_git_credential` |
| `ListGitCredentials` | IAM permission `application.gitcredentials.read` | `application.ListGitCredentials` | ✅ | ✅ `git_credential_list_git_credentials` |
| `DeleteGitCredential` | IAM permission `application.gitcredentials.delete` | `application.DeleteGitCredential` | ✅ | ✅ `git_credential_delete_git_credential` ⚠ |

### Application — `GitHubAppService` (5)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `GetGitHubInstallUrl` | IAM permission `application.gitcredentials.create` | `application.GetGitHubInstallURL` | ✅ | ✅ `git_hub_app_get_git_hub_install_url` |
| `CompleteGitHubInstallation` | IAM permission `application.gitcredentials.create` | `application.CompleteGitHubInstallation` | ✅ | ✅ `git_hub_app_complete_git_hub_installation` |
| `ListGitHubInstallations` | IAM permission `application.gitcredentials.read` | `application.ListGitHubInstallations` | ✅ | ✅ `git_hub_app_list_git_hub_installations` |
| `DeleteGitHubInstallation` | IAM permission `application.gitcredentials.delete` | `application.DeleteGitHubInstallation` | ✅ | ✅ `git_hub_app_delete_git_hub_installation` ⚠ |
| `ListGitHubRepositories` | IAM permission `application.gitcredentials.read` | `application.ListGitHubRepositories` | ✅ | ✅ `git_hub_app_list_git_hub_repositories` |

### Application — `JobService` (7)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateJob` | IAM permission `application.jobs.create` | `application.CreateJob` | ✅ | ✅ `job_create_job` |
| `GetJob` | IAM permission `application.jobs.read` | `application.GetJob`<br>`application.WaitJob` | ✅ | ✅ `job_get_job` |
| `ListJobs` | IAM permission `application.jobs.read` | `application.ListJobs` | ✅ | ✅ `job_list_jobs` |
| `UpdateJob` | IAM permission `application.jobs.update` | `application.UpdateJob` | ✅ | ✅ `job_update_job` |
| `DeleteJob` | IAM permission `application.jobs.delete` | `application.DeleteJob` | ✅ | ✅ `job_delete_job` ⚠ |
| `RunJob` | IAM permission `application.jobs.run` | `application.RunJob` | ✅ | ✅ `job_run_job` |
| `ListJobRuns` | IAM permission `application.jobs.read` | `application.ListJobRuns` | ✅ | ✅ `job_list_job_runs` |

### Application — `VolumeService` (5)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateVolume` | IAM permission `application.volumes.create`, `application.volumes.delete` | `application.CreateVolume` | ✅ | ✅ `volume_create_volume` |
| `GetVolume` | IAM permission `application.volumes.read` | `application.GetVolume`<br>`application.WaitVolume` | ✅ | ✅ `volume_get_volume` |
| `ListVolumes` | IAM permission `application.volumes.read` | `application.ListVolumes` | ✅ | ✅ `volume_list_volumes` |
| `UpdateVolume` | IAM permission `application.volumes.update` | `application.UpdateVolume` | ✅ | ✅ `volume_update_volume` |
| `DeleteVolume` | IAM permission `application.volumes.delete` | `application.DeleteVolume` | ✅ | ✅ `volume_delete_volume` ⚠ |

### Audit Log — `AuditService` (5)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `ListAuditEvents` | IAM permission `audit.events.read` | `audit.ListAuditEvents` | ✅ | ✅ `audit_list_audit_events` |
| `GetAuditEvent` | IAM permission `audit.events.read` | `audit.GetAuditEvent` | ✅ | ✅ `audit_get_audit_event` |
| `GetRetentionPolicy` | IAM permission `audit.retentionpolicies.read` | `audit.GetRetentionPolicy` | ✅ | ✅ `audit_get_retention_policy` |
| `UpdateRetentionPolicy` | IAM permission `audit.retentionpolicies.update` | `audit.UpdateRetentionPolicy` | ✅ | ✅ `audit_update_retention_policy` |
| `GetArchiveSigningKeys` | IAM permission `audit.events.read` | `audit.GetArchiveSigningKeys` | ✅ | ✅ `audit_get_archive_signing_keys` |

### Build — `BuildService` (7)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateSourceUpload` | IAM permission `build.builds.create` | `build.CreateSourceUpload` | — | ✅ `build_create_source_upload` |
| `TriggerBuild` | IAM permission `build.builds.create` | `build.TriggerBuild` | ✅ | ✅ `build_trigger_build` |
| `GetBuild` | IAM permission `build.builds.read` | `build.GetBuild`<br>`build.WaitBuild` | ✅ | ✅ `build_get_build` |
| `CancelBuild` | IAM permission `build.builds.cancel` | `build.CancelBuild` | ✅ | ✅ `build_cancel_build` |
| `GetBuildLogs` | IAM permission `build.builds.read` | `build.GetBuildLogs` | ✅ | ✅ `build_get_build_logs` |
| `FollowBuildLogs` (server stream) | IAM permission `build.builds.read` | `build.FollowBuildLogs` | ✅ | — |
| `ListBuilds` | IAM permission `build.builds.read` | `build.ListBuilds` | ✅ | ✅ `build_list_builds` |

### Config — `ConfigService` (4)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateConfigRevision` | IAM permission `config.configs.create` | `config.CreateConfigRevision` | ✅ | ✅ `config_create_config_revision` |
| `GetConfigRevision` | IAM permission `config.configs.read` | `config.GetConfigRevision` | ✅ | ✅ `config_get_config_revision` |
| `ListConfigRevisions` | IAM permission `config.configs.read` | `config.ListConfigRevisions` | ✅ | ✅ `config_list_config_revisions` |
| `DeleteConfigRevision` | IAM permission `config.configs.delete` | `config.DeleteConfigRevision` | ✅ | ✅ `config_delete_config_revision` ⚠ |

### Database — `DatabaseService` (15)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateDatabase` | IAM permission `database.databases.create`, `database.databases.restore` | `database.CreateDatabase` | ✅ | ✅ `database_create_database` |
| `GetDatabase` | IAM permission `database.databases.read` | `database.GetDatabase`<br>`database.WaitDatabase` | ✅ | ✅ `database_get_database` |
| `ListDatabases` | IAM permission `database.databases.read` | `database.ListDatabases` | ✅ | ✅ `database_list_databases` |
| `GetLimits` | IAM permission `database.databases.read` | `database.GetLimits` | ✅ | ✅ `database_get_limits` |
| `UpdateDatabase` | IAM permission `database.databases.update` | `database.UpdateDatabase` | ✅ | ✅ `database_update_database` |
| `DeleteDatabase` | IAM permission `database.databases.delete` | `database.DeleteDatabase` | ✅ | ✅ `database_delete_database` ⚠ |
| `StopDatabase` | IAM permission `database.databases.stop` | `database.StopDatabase` | ✅ | ✅ `database_stop_database` |
| `StartDatabase` | IAM permission `database.databases.start` | `database.StartDatabase` | ✅ | ✅ `database_start_database` |
| `GetConnectionInfo` | IAM permission `database.databases.read` | `database.GetConnectionInfo` | ✅ | ✅ `database_get_connection_info` |
| `ReadDatabaseCredentials` | IAM permission `database.credentials.read` | `database.ReadDatabaseCredentials` | ✅ | ✅ `database_read_database_credentials` ⚠ |
| `RotateDatabaseCredentials` | IAM permission `database.credentials.rotate` | `database.RotateDatabaseCredentials` | ✅ | ✅ `database_rotate_database_credentials` ⚠ |
| `ListBackups` | IAM permission `database.databases.read` | `database.ListBackups`<br>`database.WaitBackup` | ✅ | ✅ `database_list_backups` |
| `TriggerBackup` | IAM permission `database.backups.create` | `database.TriggerBackup` | ✅ | ✅ `database_trigger_backup` |
| `ListRestorePoints` | IAM permission `database.databases.read` | `database.ListRestorePoints` | ✅ | ✅ `database_list_restore_points` |
| `GetUsage` | IAM permission `database.databases.read` | `database.GetUsage` | ✅ | ✅ `database_get_usage` |

### Workspace — `WorkspaceService` (10)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateWorkspace` | IAM permission `workspace.workspaces.create`, `workspace.workspaces.useInternet`, `workspace.workspaces.mountVolume`, `workspace.workspaces.useApplication` | `workspace.CreateWorkspace` | ✅ | ✅ `workspace_create_workspace` |
| `GetWorkspace` | IAM permission `workspace.workspaces.read` | `workspace.GetWorkspace`<br>`workspace.WaitWorkspace` | ✅ | ✅ `workspace_get_workspace` |
| `ListWorkspaces` | IAM permission `workspace.workspaces.read` | `workspace.ListWorkspaces` | ✅ | ✅ `workspace_list_workspaces` |
| `ListWorkspaceImages` | IAM permission `workspace.workspaces.read` | `workspace.ListWorkspaceImages` | ✅ | ✅ `workspace_list_workspace_images` |
| `DeleteWorkspace` | IAM permission `workspace.workspaces.delete` | `workspace.DeleteWorkspace` | ✅ | ✅ `workspace_delete_workspace` ⚠ |
| `ExecCommand` | IAM permission `workspace.workspaces.exec` | `workspace.ExecCommand` | ✅ | ✅ `workspace_exec_command` |
| `StartExec` | IAM permission `workspace.workspaces.exec` | `workspace.StartExec` | ✅ | ✅ `workspace_start_exec` |
| `GetExec` | IAM permission `workspace.workspaces.exec` | `workspace.GetExec` | ✅ | ✅ `workspace_get_exec` |
| `WriteFile` | IAM permission `workspace.workspaces.exec` | `workspace.WriteFile` | ✅ | ✅ `workspace_write_file` |
| `ReadFile` | IAM permission `workspace.workspaces.exec` | `workspace.ReadFile` | ✅ | ✅ `workspace_read_file` |

### Function — `FunctionService` (12)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateFunction` | IAM permission `function.functions.create` | `function.CreateFunction` | ✅ | ✅ `function_create_function` |
| `GetFunction` | IAM permission `function.functions.read` | `function.GetFunction` | ✅ | ✅ `function_get_function` |
| `ListFunctions` | IAM permission `function.functions.read` | `function.ListFunctions` | ✅ | ✅ `function_list_functions` |
| `UpdateFunction` | IAM permission `function.functions.update` | `function.UpdateFunction` | ✅ | ✅ `function_update_function` |
| `DeleteFunction` | IAM permission `function.functions.delete` | `function.DeleteFunction` | ✅ | ✅ `function_delete_function` ⚠ |
| `CreateFunctionVersion` | IAM permission `function.versions.create` | `function.CreateFunctionVersion` | ✅ | ✅ `function_create_function_version` |
| `GetFunctionVersion` | IAM permission `function.versions.read` | `function.GetFunctionVersion` | ✅ | ✅ `function_get_function_version` |
| `ListFunctionVersions` | IAM permission `function.versions.read` | `function.ListFunctionVersions`<br>`function.WaitFunctionVersion` | ✅ | ✅ `function_list_function_versions` |
| `ActivateFunctionVersion` | IAM permission `function.versions.update` | `function.ActivateFunctionVersion` | ✅ | ✅ `function_activate_function_version` |
| `DeployFunction` | IAM permission `function.versions.create`, `function.versions.update` | `function.DeployFunction` | ✅ | ✅ `function_deploy_function` |
| `GetFunctionSource` | IAM permission `function.sources.read` | `function.GetFunctionSource` | ✅ | ✅ `function_get_function_source` |
| `InvokeFunction` | IAM permission `function.functions.invoke` | `function.InvokeFunction` | — | ✅ `function_invoke_function` |

### IAM — `IamAdminService` (32)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `GetCurrentUser` | Only the authenticated caller themselves (the ID is taken from headers; request values are not trusted) | `iam.GetCurrentUser` | ✅ | ✅ `iam_admin_get_current_user` |
| `ListUsers` | Organization membership/role (decided in the service layer) | `iam.ListUsers` | ✅ | ✅ `iam_admin_list_users` |
| `ListMcpClients` | Only the authenticated caller's own clients (no permission check; not an MCP tool) | `iam.ListMcpClients` | ✅ | — |
| `DeleteMcpClient` | Only the authenticated caller's own clients (no permission check; not an MCP tool) | `iam.DeleteMcpClient` | ✅ | — |
| `CreateServiceAccount` | IAM permission `iam.serviceaccounts.create` | `iam.CreateServiceAccount` | ✅ | ✅ `iam_admin_create_service_account` |
| `GetServiceAccount` | IAM permission `iam.serviceaccounts.read` | `iam.GetServiceAccount` | ✅ | ✅ `iam_admin_get_service_account` |
| `ListServiceAccounts` | IAM permission `iam.serviceaccounts.read` | `iam.ListServiceAccounts` | ✅ | ✅ `iam_admin_list_service_accounts` |
| `DeleteServiceAccount` | IAM permission `iam.serviceaccounts.delete` | `iam.DeleteServiceAccount` | ✅ | ✅ `iam_admin_delete_service_account` ⚠ |
| `RotateServiceAccountKey` | IAM permission `iam.serviceaccounts.rotateKey` | `iam.RotateServiceAccountKey` | ✅ | — |
| `CreateWorkloadIdentityBinding` | IAM permission `iam.workloadidentitybindings.create` | `iam.CreateFunctionWorkloadIdentityBinding`<br>`iam.CreateJobWorkloadIdentityBinding`<br>`iam.CreateWorkloadIdentityBinding` | ✅ | — |
| `ListWorkloadIdentityBindings` | IAM permission `iam.workloadidentitybindings.read` | `iam.ListWorkloadIdentityBindings` | ✅ | ✅ `iam_admin_list_workload_identity_bindings` |
| `DeleteWorkloadIdentityBinding` | IAM permission `iam.workloadidentitybindings.delete` | `iam.DeleteWorkloadIdentityBinding` | ✅ | ✅ `iam_admin_delete_workload_identity_binding` ⚠ |
| `CreateGroup` | IAM permission `iam.groups.create` | `iam.CreateGroup` | ✅ | ✅ `iam_admin_create_group` |
| `GetGroup` | IAM permission `iam.groups.read` | `iam.GetGroup` | ✅ | ✅ `iam_admin_get_group` |
| `ListGroups` | IAM permission `iam.groups.read` | `iam.ListGroups` | ✅ | ✅ `iam_admin_list_groups` |
| `DeleteGroup` | IAM permission `iam.groups.delete` | `iam.DeleteGroup` | ✅ | ✅ `iam_admin_delete_group` ⚠ |
| `AddGroupMember` | IAM permission `iam.groupmembers.create` | `iam.AddGroupMember` | ✅ | — |
| `RemoveGroupMember` | IAM permission `iam.groupmembers.delete` | `iam.RemoveGroupMember` | ✅ | ✅ `iam_admin_remove_group_member` |
| `ListGroupMembers` | IAM permission `iam.groups.read` | `iam.ListGroupMembers` | ✅ | ✅ `iam_admin_list_group_members` |
| `CreateCustomRole` | IAM permission `iam.roles.create` | `iam.CreateCustomRole` | ✅ | ✅ `iam_admin_create_custom_role` |
| `UpdateCustomRole` | IAM permission `iam.roles.update` (built-in roles are rejected in the service layer) | `iam.UpdateCustomRole`<br>`iam.UpdateCustomRolePermissions` | ✅ | — |
| `DeleteCustomRole` | IAM permission `iam.roles.delete` (built-in roles are rejected in the service layer) | `iam.DeleteCustomRole` | ✅ | ✅ `iam_admin_delete_custom_role` ⚠ |
| `GetRole` | IAM permission `iam.roles.read` for project roles; authentication only for built-in roles | `iam.GetRole` | ✅ | ✅ `iam_admin_get_role` |
| `ListRoles` | IAM permission `iam.roles.read` when project_id is given; authentication only when omitted (built-in role list) | `iam.ListRoles` | ✅ | ✅ `iam_admin_list_roles` |
| `CreateRoleBinding` | IAM permission `iam.rolebindings.create` | `iam.CreateRoleBinding` | ✅ | — |
| `DeleteRoleBinding` | IAM permission `iam.rolebindings.delete` | `iam.DeleteRoleBinding` | ✅ | ✅ `iam_admin_delete_role_binding` ⚠ |
| `ListRoleBindings` | IAM permission `iam.rolebindings.read` | `iam.ListRoleBindings` | ✅ | ✅ `iam_admin_list_role_bindings` |
| `ListServiceAccountPermissions` | IAM permission `iam.rolebindings.read` | `iam.ListServiceAccountPermissions` | — | ✅ `iam_admin_list_service_account_permissions` |
| `ListPermissions` | Authentication only (no additional authorization) | `iam.ListPermissions` | ✅ | ✅ `iam_admin_list_permissions` |
| `ListAccessRequests` | IAM permission `iam.rolebindings.create` | `iam.ListAccessRequests` | ✅ | ✅ `iam_admin_list_access_requests` |
| `ApproveAccessRequest` | IAM permission `iam.rolebindings.create` | `iam.ApproveAccessRequest` | ✅ | — |
| `RejectAccessRequest` | IAM permission `iam.rolebindings.create` | `iam.RejectAccessRequest` | ✅ | ✅ `iam_admin_reject_access_request` ⚠ |

### KV — `KVService` (10)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateKVStore` | IAM permission `kv.stores.create` | `kv.CreateKVStore` | ✅ | ✅ `k_v_create_k_v_store` |
| `GetKVStore` | IAM permission `kv.stores.read` | `kv.GetKVStore`<br>`kv.WaitKVStore` | ✅ | ✅ `k_v_get_k_v_store` |
| `ListKVStores` | IAM permission `kv.stores.read` | `kv.ListKVStores` | ✅ | ✅ `k_v_list_k_v_stores` |
| `UpdateKVStore` | IAM permission `kv.stores.update` | `kv.UpdateKVStore` | ✅ | ✅ `k_v_update_k_v_store` |
| `DeleteKVStore` | IAM permission `kv.stores.delete` | `kv.DeleteKVStore` | ✅ | ✅ `k_v_delete_k_v_store` ⚠ |
| `StopKVStore` | IAM permission `kv.stores.stop` | `kv.StopKVStore` | ✅ | ✅ `k_v_stop_k_v_store` ⚠ |
| `StartKVStore` | IAM permission `kv.stores.start` | `kv.StartKVStore` | ✅ | ✅ `k_v_start_k_v_store` |
| `GetConnectionInfo` | IAM permission `kv.stores.read` | `kv.GetConnectionInfo` | ✅ | ✅ `k_v_get_connection_info` |
| `ReadKVCredentials` | IAM permission `kv.credentials.read` | `kv.ReadKVCredentials` | ✅ | ✅ `k_v_read_k_v_credentials` ⚠ |
| `RotateKVCredentials` | IAM permission `kv.credentials.rotate` | `kv.RotateKVCredentials` | ✅ | ✅ `k_v_rotate_k_v_credentials` ⚠ |

### Manifest — `ManifestService` (9)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `PlanManifest` | IAM permission `manifest.manifests.apply` | — | — | ✅ `manifest_plan_manifest` |
| `ApplyManifest` (server stream) | IAM permission `manifest.manifests.apply` | — | — | ✅ `manifest_apply_manifest` ⚠ |
| `CreateTemplate` | IAM permission `manifest.templates.create` | — | — | ✅ `manifest_create_template` |
| `AddTemplateVersion` | IAM permission `manifest.templates.create` | — | — | ✅ `manifest_add_template_version` |
| `ListTemplates` | IAM permission `manifest.templates.read` | — | — | ✅ `manifest_list_templates` |
| `GetTemplate` | IAM permission `manifest.templates.read` | — | — | ✅ `manifest_get_template` |
| `DeleteTemplate` | IAM permission `manifest.templates.delete` | — | — | ✅ `manifest_delete_template` ⚠ |
| `PublishTemplate` | IAM permission `manifest.templates.read` | — | — | ✅ `manifest_publish_template` ⚠ |
| `UnpublishTemplate` | IAM permission `manifest.templates.delete` | — | — | ✅ `manifest_unpublish_template` ⚠ |

### Metering — `MeteringService` (3)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `GetProjectUsage` | IAM permission `metering.usage.read` | `metering.GetProjectUsage` | ✅ | ✅ `metering_get_project_usage` |
| `GetOrganizationProjectUsage` | Organization owner (decided in the service layer, because former members of a deleted Project lose their RoleBindings) | `metering.GetOrganizationProjectUsage` | ✅ | ✅ `metering_get_organization_project_usage` |
| `ListMeters` | IAM permission `metering.usage.read` | `metering.ListMeters` | ✅ | ✅ `metering_list_meters` |

### Notification — `NotificationService` (11)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `ListNotifications` | Only the authenticated caller themselves (the ID is taken from headers; request values are not trusted) | `notification.ListNotifications` | ✅ | ✅ `notification_list_notifications` |
| `WatchNotifications` (server stream) | Only the authenticated caller themselves (the ID is taken from headers; request values are not trusted) | `notification.WatchNotifications` | ✅ | — |
| `MarkAsRead` | Only the authenticated caller themselves (the ID is taken from headers; request values are not trusted) | `notification.MarkAsRead` | ✅ | ✅ `notification_mark_as_read` |
| `MarkAllAsRead` | Only the authenticated caller themselves (the ID is taken from headers; request values are not trusted) | `notification.MarkAllAsRead` | ✅ | ✅ `notification_mark_all_as_read` |
| `GetUnreadCount` | Only the authenticated caller themselves (the ID is taken from headers; request values are not trusted) | `notification.GetUnreadCount` | ✅ | ✅ `notification_get_unread_count` |
| `CreateDestination` | IAM permission `notification.destinations.create` | `notification.CreateDestination` | ✅ | — |
| `ListDestinations` | IAM permission `notification.destinations.read` | `notification.ListDestinations` | ✅ | — |
| `GetDestination` | IAM permission `notification.destinations.read` | `notification.GetDestination` | ✅ | — |
| `UpdateDestination` | IAM permission `notification.destinations.update` | `notification.UpdateDestination` | ✅ | — |
| `DeleteDestination` | IAM permission `notification.destinations.delete` | `notification.DeleteDestination` | ✅ | — |
| `TestDestination` | IAM permission `notification.destinations.update` | `notification.TestDestination` | ✅ | — |

### Organization — `OrganizationService` (6)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateOrganization` | Authentication only (no additional authorization) | `organization.CreateOrganization` | ✅ | ✅ `organization_create_organization` |
| `GetOrganization` | Organization membership/role (decided in the service layer) | `organization.GetOrganization` | ✅ | ✅ `organization_get_organization` |
| `ListOrganizations` | Organization membership/role (decided in the service layer) | `organization.ListOrganizations` | ✅ | ✅ `organization_list_organizations` |
| `AddMember` | Organization membership/role (decided in the service layer) | `organization.AddMember` | ✅ | — |
| `RemoveMember` | Organization membership/role (decided in the service layer) | `organization.RemoveMember` | ✅ | ✅ `organization_remove_member` ⚠ |
| `ListMembers` | Organization membership/role (decided in the service layer) | `organization.ListMembers` | ✅ | ✅ `organization_list_members` |

### Project — `ProjectService` (20)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateProject` | Organization membership/role (decided in the service layer) | `project.CreateProject` | ✅ | ✅ `project_create_project` |
| `GetProject` | IAM permission `project.projects.read` | `project.GetProject` | ✅ | ✅ `project_get_project` |
| `ListProjects` | Organization membership/role (decided in the service layer) | `project.ListProjects` | ✅ | ✅ `project_list_projects` |
| `DeleteProject` | IAM permission `project.projects.delete` | `project.DeleteProject` | ✅ | ✅ `project_delete_project` ⚠ |
| `UndeleteProject` | IAM permission `project.projects.delete` | `project.UndeleteProject` | ✅ | ✅ `project_undelete_project` |
| `UpdateProject` | IAM permission `project.projects.update` | `project.UpdateProject` | ✅ | ✅ `project_update_project` |
| `CreateEnvironment` | IAM permission `project.environments.create` (also `project.environments.delete` when `task_id` is given) | `project.CreateEnvironment` | ✅ | ✅ `project_create_environment` |
| `GetEnvironment` | IAM permission `project.environments.read` | `project.GetEnvironment`<br>`project.WaitEnvironment` | ✅ | ✅ `project_get_environment` |
| `ListEnvironments` | IAM permission `project.environments.read` | `project.ListEnvironments` | ✅ | ✅ `project_list_environments` |
| `UpdateEnvironment` | IAM permission `project.environments.update` | `project.UpdateEnvironment` | ✅ | ✅ `project_update_environment` |
| `DeleteEnvironment` | IAM permission `project.environments.delete` | `project.DeleteEnvironment` | ✅ | ✅ `project_delete_environment` ⚠ |
| `CreateTask` | IAM permission `project.tasks.create` | `project.CreateTask` | ✅ | ✅ `project_create_task` |
| `GetTask` | IAM permission `project.tasks.read` | `project.GetTask` | ✅ | ✅ `project_get_task` |
| `ListTasks` | IAM permission `project.tasks.read` | `project.ListTasks` | ✅ | ✅ `project_list_tasks` |
| `ExtendTask` | IAM permission `project.tasks.update` | `project.ExtendTask` | ✅ | ✅ `project_extend_task` |
| `CloseTask` | IAM permission `project.tasks.delete`, `project.environments.delete` | `project.CloseTask` | ✅ | ✅ `project_close_task` ⚠ |
| `EnableService` | IAM permission `project.services.enable` | `project.EnableService` | ✅ | ✅ `project_enable_service` |
| `DisableService` | IAM permission `project.services.disable` | `project.DisableService` | ✅ | ✅ `project_disable_service` |
| `ListEnabledServices` | IAM permission `project.services.read` | `project.ListEnabledServices`<br>`project.WaitServiceActive` | ✅ | ✅ `project_list_enabled_services` |
| `ListAvailableServices` | IAM permission `project.services.read` | `project.ListAvailableServices` | ✅ | ✅ `project_list_available_services` |

### Pub/Sub — `PubSubService` (16)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateTopic` | IAM permission `pubsub.topics.create`, `pubsub.topics.delete` | `pubsub.CreateTopic` | ✅ | ✅ `pub_sub_create_topic` |
| `GetTopic` | IAM permission `pubsub.topics.read` | `pubsub.DeleteTopic`<br>`pubsub.GetTopic`<br>`pubsub.WaitTopic` | ✅ | ✅ `pub_sub_get_topic` |
| `ListTopics` | IAM permission `pubsub.topics.read` | `pubsub.ListTopics` | ✅ | ✅ `pub_sub_list_topics` |
| `UpdateTopic` | IAM permission `pubsub.topics.update` | `pubsub.UpdateTopic` | ✅ | ✅ `pub_sub_update_topic` |
| `DeleteTopic` | IAM permission `pubsub.topics.delete` | `pubsub.DeleteTopic` | ✅ | ✅ `pub_sub_delete_topic` ⚠ |
| `CreateSubscription` | IAM permission `pubsub.subscriptions.create`, `pubsub.subscriptions.delete` | `pubsub.CreateSubscription` | ✅ | ✅ `pub_sub_create_subscription` |
| `GetSubscription` | IAM permission `pubsub.subscriptions.read` | `pubsub.DeleteSubscription`<br>`pubsub.GetSubscription`<br>`pubsub.WaitSubscription` | ✅ | ✅ `pub_sub_get_subscription` |
| `ListSubscriptions` | IAM permission `pubsub.subscriptions.read` | `pubsub.ListSubscriptions` | ✅ | ✅ `pub_sub_list_subscriptions` |
| `UpdateSubscription` | IAM permission `pubsub.subscriptions.update` | `pubsub.UpdateSubscription` | ✅ | ✅ `pub_sub_update_subscription` |
| `DeleteSubscription` | IAM permission `pubsub.subscriptions.delete` | `pubsub.DeleteSubscription` | ✅ | ✅ `pub_sub_delete_subscription` ⚠ |
| `IssueCredentials` | IAM permission `pubsub.credentials.issuePublisher` / `pubsub.credentials.issueSubscriber` (the one matching the requested role) | `pubsub.IssueCredentials` | ✅ | ✅ `pub_sub_issue_credentials` |
| `RevokeCredentials` | IAM permission `pubsub.credentials.revoke` | `pubsub.RevokeCredentials` | ✅ | ✅ `pub_sub_revoke_credentials` ⚠ |
| `GetUsage` | IAM permission `pubsub.usage.read` | `pubsub.GetUsage` | ✅ | ✅ `pub_sub_get_usage` |
| `GetLimits` | IAM permission `pubsub.usage.read` | `pubsub.GetLimits` | ✅ | ✅ `pub_sub_get_limits` |
| `PublishMessage` | IAM permission `pubsub.messages.publish` | `pubsub.PublishMessage` | ✅ | ✅ `pub_sub_publish_message` |
| `PeekMessages` | IAM permission `pubsub.messages.peek` | `pubsub.PeekMessages` | ✅ | ✅ `pub_sub_peek_messages` |

### Registry — `RegistryService` (4)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `ListRepositories` | IAM permission `registry.repositories.read` | `registry.ListRepositories` | ✅ | ✅ `registry_list_repositories` |
| `ListTags` | IAM permission `registry.repositories.read` | `registry.ListTags` | ✅ | ✅ `registry_list_tags` |
| `DeleteRepository` | IAM permission `registry.repositories.delete` + not referenced by a running Release | `registry.DeleteRepository` | ✅ | ✅ `registry_delete_repository` ⚠ |
| `DeleteTag` | IAM permission `registry.repositories.delete` + not referenced by a running Release | `registry.DeleteTag` | ✅ | ✅ `registry_delete_tag` ⚠ |

### Release — `ReleaseService` (5)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateRelease` | IAM permission `release.releases.create` | `release.CreateRelease` | ✅ | ✅ `release_create_release` |
| `GetRelease` | IAM permission `release.releases.read` | `release.GetRelease`<br>`release.WaitRelease` | ✅ | ✅ `release_get_release` |
| `ListReleases` | IAM permission `release.releases.read` | `release.ListReleases` | ✅ | ✅ `release_list_releases` |
| `PromoteRelease` | IAM permission `release.releases.update` | `release.PromoteRelease` | ✅ | ✅ `release_promote_release` |
| `RollbackRelease` | IAM permission `release.releases.update` | `release.RollbackRelease` | ✅ | ✅ `release_rollback_release` |

### Routing — `RoutingService` (7)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateCustomDomain` | IAM permission `routing.customdomains.create`, `routing.customdomains.delete` | `routing.CreateCustomDomain` | ✅ | ✅ `routing_create_custom_domain` |
| `GetCustomDomain` | IAM permission `routing.customdomains.read` | `routing.DeleteCustomDomain`<br>`routing.GetCustomDomain`<br>`routing.WaitCustomDomain` | ✅ | ✅ `routing_get_custom_domain` |
| `ListCustomDomains` | IAM permission `routing.customdomains.read` | `routing.ListCustomDomains` | ✅ | ✅ `routing_list_custom_domains` |
| `VerifyCustomDomain` | IAM permission `routing.customdomains.create` | `routing.VerifyCustomDomain` | ✅ | ✅ `routing_verify_custom_domain` |
| `UpdateCustomDomain` | IAM permission `routing.customdomains.update` | `routing.UpdateCustomDomain` | — | ✅ `routing_update_custom_domain` |
| `DeleteCustomDomain` | IAM permission `routing.customdomains.delete` | `routing.DeleteCustomDomain` | ✅ | ✅ `routing_delete_custom_domain` ⚠ |
| `GetLimits` | IAM permission `routing.customdomains.read` | `routing.GetLimits` | ✅ | ✅ `routing_get_limits` |

### Secret — `SecretService` (12)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateSecret` | IAM permission `secret.secrets.create`, `secret.secrets.delete` | `secret.CreateSecret` | ✅ | ✅ `secret_create_secret` |
| `GetSecret` | IAM permission `secret.secrets.read` | `secret.DeleteSecret`<br>`secret.GetSecret` | ✅ | ✅ `secret_get_secret` |
| `ListSecrets` | IAM permission `secret.secrets.read` | `secret.ListSecrets` | ✅ | ✅ `secret_list_secrets` |
| `UpdateSecret` | IAM permission `secret.secrets.update` | `secret.UpdateSecret` | ✅ | ✅ `secret_update_secret` |
| `DeleteSecret` | IAM permission `secret.secrets.delete` | `secret.DeleteSecret` | ✅ | ✅ `secret_delete_secret` ⚠ |
| `RestoreSecret` | IAM permission `secret.secrets.delete` | `secret.RestoreSecret` | ✅ | ✅ `secret_restore_secret` |
| `AddSecretVersion` | IAM permission `secret.versions.create` | `secret.AddSecretVersion` | ✅ | — |
| `ListSecretVersions` | IAM permission `secret.secrets.read` | `secret.ListSecretVersions` | ✅ | ✅ `secret_list_secret_versions` |
| `EnableSecretVersion` | IAM permission `secret.versions.update` | `secret.EnableSecretVersion` | ✅ | ✅ `secret_enable_secret_version` |
| `DisableSecretVersion` | IAM permission `secret.versions.update` | `secret.DisableSecretVersion` | ✅ | ✅ `secret_disable_secret_version` ⚠ |
| `DestroySecretVersion` | IAM permission `secret.versions.destroy` | `secret.DestroySecretVersion` | ✅ | ✅ `secret_destroy_secret_version` ⚠ |
| `AccessSecretVersion` | IAM permission `secret.versions.access` | `secret.AccessSecretVersion` | ✅ | — |

### Storage — `StorageService` (11)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `CreateBucket` | IAM permission `storage.buckets.create`, `storage.buckets.delete` | `storage.CreateBucket` | ✅ | ✅ `storage_create_bucket` |
| `GetBucket` | IAM permission `storage.buckets.read` | `storage.DeleteBucket`<br>`storage.GetBucket`<br>`storage.WaitBucket` | ✅ | ✅ `storage_get_bucket` |
| `ListBuckets` | IAM permission `storage.buckets.read` | `storage.ListBuckets` | ✅ | ✅ `storage_list_buckets` |
| `UpdateBucket` | IAM permission `storage.buckets.update` | `storage.UpdateBucket` | — | ✅ `storage_update_bucket` |
| `DeleteBucket` | IAM permission `storage.buckets.delete` | `storage.DeleteBucket` | ✅ | ✅ `storage_delete_bucket` ⚠ |
| `RestoreBucket` | IAM permission `storage.buckets.update` | `storage.RestoreBucket` | ✅ | ✅ `storage_restore_bucket` |
| `GetStorageCredentials` | IAM permission `storage.data.read`, `storage.data.write`, `storage.data.delete` | `storage.GetStorageCredentials` | ✅ | ✅ `storage_get_storage_credentials` |
| `PutObject` | IAM permission `storage.objects.write`, `storage.data.write` | `storage.PutObject` | ✅ | ✅ `storage_put_object` |
| `GetObject` | IAM permission `storage.objects.read`, `storage.data.read` | `storage.GetObject` | ✅ | ✅ `storage_get_object` |
| `ListObjects` | IAM permission `storage.objects.read`, `storage.data.read` | `storage.ListObjects` | ✅ | ✅ `storage_list_objects` |
| `GetLimits` | IAM permission `storage.buckets.read` | `storage.GetLimits` | ✅ | ✅ `storage_get_limits` |

### Workload Observability — `WorkloadObservabilityService` (3)

| RPC | Authorization | SDK (tenant) | CLI (`minerva`) | MCP (Tenant listener) |
|---|---|---|---|---|
| `GetWorkloadLogs` (server stream) | IAM permission `workloadobs.logs.read` | `workloadobs.GetWorkloadLogs` | ✅ | — |
| `QueryWorkloadLogs` | IAM permission `workloadobs.logs.read` | `workloadobs.QueryWorkloadLogs` | ✅ | ✅ `workload_observability_query_workload_logs` |
| `GetWorkloadMetrics` | IAM permission `workloadobs.metrics.read` | `workloadobs.GetWorkloadMetrics` | ✅ | ✅ `workload_observability_get_workload_metrics` |

## Platform Admin API

For Operators / trusted system services. Through the internal entry point.

### AI — `AiOperatorService` (6)

| RPC | Authorization | SDK (operator) | CLI (`minerva-operator`) | MCP (Operator listener) |
|---|---|---|---|---|
| `CreateOperatorAiCredential` | Operator | `aiplatform.CreateCredential` | ✅ | — |
| `UpdateOperatorAiCredential` | Operator | `aiplatform.UpdateCredential` | ✅ | — |
| `DeleteOperatorAiCredential` | Operator | `aiplatform.DeleteCredential` | ✅ | — |
| `SetOperatorAiCredentialEnabled` | Operator | `aiplatform.SetCredentialEnabled` | ✅ | — |
| `GetOperatorAiCredential` | Operator | `aiplatform.GetCredential` | ✅ | — |
| `VerifyOperatorAiCredential` | Operator | `aiplatform.VerifyCredential` | ✅ | — |

### Application — `ApplicationPlatformAdminService` (1)

| RPC | Authorization | SDK (operator) | CLI (`minerva-operator`) | MCP (Operator listener) |
|---|---|---|---|---|
| `ListOrphanedResources` | Operator or trusted system service | `applicationplatform.ListOrphanedResources` | ✅ | ✅ `application_platform_admin_list_orphaned_resources` |

### Audit Log — `AuditPlatformAdminService` (3)

| RPC | Authorization | SDK (operator) | CLI (`minerva-operator`) | MCP (Operator listener) |
|---|---|---|---|---|
| `ListPlatformAuditEvents` | Operator or trusted system service | `auditplatform.ListPlatformAuditEvents` | ✅ | — |
| `GetPlatformAuditEvent` | Operator or trusted system service | `auditplatform.GetPlatformAuditEvent` | ✅ | — |
| `ListArchiveBuckets` | Operator or trusted system service | `auditplatform.ListArchiveBuckets` | — | — |

### Database — `DatabasePlatformAdminService` (2)

| RPC | Authorization | SDK (operator) | CLI (`minerva-operator`) | MCP (Operator listener) |
|---|---|---|---|---|
| `ListDatabasesAcrossProjects` | Operator or trusted system service | `databaseplatform.ListDatabasesAcrossProjects` | ✅ | ✅ `database_platform_admin_list_databases_across_projects` |
| `ForceStopDatabase` | Operator or trusted system service | `databaseplatform.ForceStopDatabase` | ✅ | ✅ `database_platform_admin_force_stop_database` ⚠ |

### Function — `FunctionPlatformAdminService` (1)

| RPC | Authorization | SDK (operator) | CLI (`minerva-operator`) | MCP (Operator listener) |
|---|---|---|---|---|
| `ListFunctionsAcrossProjects` | Operator or trusted system service | `functionplatform.ListFunctionsAcrossProjects` | ✅ | ✅ `function_platform_admin_list_functions_across_projects` |

### IAM — `IamPlatformAdminService` (40)

| RPC | Authorization | SDK (operator) | CLI (`minerva-operator`) | MCP (Operator listener) |
|---|---|---|---|---|
| `RegisterPermission` | Operator or trusted system service | `platformadmin.RegisterPermission` | ✅ | ✅ `iam_platform_admin_register_permission` |
| `RegisterPredefinedRole` | Operator or trusted system service | `platformadmin.RegisterPredefinedRole` | ✅ | ✅ `iam_platform_admin_register_predefined_role` ⚠ |
| `InitializeServiceCatalog` | Operator or trusted system service | `platformadmin.InitializeServiceCatalog` | ✅ | ✅ `iam_platform_admin_initialize_service_catalog` ⚠ |
| `SeedIAMPermissions` | Operator or trusted system service | `platformadmin.SeedIAMPermissions` | ✅ | ✅ `iam_platform_admin_seed_iam_permissions` |
| `CreateInternalServiceAccount` | Operator or trusted system service | `platformadmin.CreateInternalServiceAccount` | ✅ | ✅ `iam_platform_admin_create_internal_service_account` ⚠ |
| `ListInternalServiceAccounts` | Operator or trusted system service | `platformadmin.ListInternalServiceAccounts` | ✅ | ✅ `iam_platform_admin_list_internal_service_accounts` |
| `ListProjectServiceAccounts` | Operator or trusted system service | `platformadmin.ListProjectServiceAccounts` | ✅ | ✅ `iam_platform_admin_list_project_service_accounts` |
| `RotateServiceAccountSecret` | Operator | `platformadmin.RotateServiceAccountSecret` | ✅ | ✅ `iam_platform_admin_rotate_service_account_secret` ⚠ |
| `CreateAccessRequest` | Operator | `platformadmin.CreateAccessRequest` | ✅ | ✅ `iam_platform_admin_create_access_request` |
| `WithdrawAccessRequest` | Operator | `platformadmin.WithdrawAccessRequest` | ✅ | ✅ `iam_platform_admin_withdraw_access_request` ⚠ |
| `ListAccessRequests` | Operator or trusted system service | `platformadmin.ListAccessRequests` | ✅ | ✅ `iam_platform_admin_list_access_requests` |
| `CheckRevokedMcpClients` | Trusted system service | — | — | — |
| `WhoAmI` | Only the authenticated caller themselves (the ID is taken from headers; request values are not trusted) | `platformadmin.WhoAmI` | ✅ | ✅ `iam_platform_admin_who_am_i` |
| `GrantOperator` | Operator | `platformadmin.GrantOperator` | ✅ | ✅ `iam_platform_admin_grant_operator` ⚠ |
| `RevokeOperator` | Operator | `platformadmin.RevokeOperator` | ✅ | ✅ `iam_platform_admin_revoke_operator` ⚠ |
| `ListOperators` | Operator or trusted system service | `platformadmin.ListOperators` | ✅ | ✅ `iam_platform_admin_list_operators` |
| `ListAllUsers` | Operator or trusted system service | `platformadmin.ListAllUsers` | ✅ | ✅ `iam_platform_admin_list_all_users` |
| `DeactivateUser` | Operator | `platformadmin.DeactivateUser` | ✅ | ✅ `iam_platform_admin_deactivate_user` ⚠ |
| `ReactivateUser` | Operator | `platformadmin.ReactivateUser` | ✅ | ✅ `iam_platform_admin_reactivate_user` |
| `RemovePrincipalFromOrganization` | Trusted system service | `platformadmin.RemovePrincipalFromOrganization` | — | ✅ `iam_platform_admin_remove_principal_from_organization` ⚠ |
| `CheckUser` | Trusted system service | `platformadmin.CheckUser` | — | ✅ `iam_platform_admin_check_user` |
| `GetAppliedProjectServices` | Trusted system service | `platformadmin.GetAppliedProjectServices` | — | ✅ `iam_platform_admin_get_applied_project_services` |
| `RegisterTrustedSystemService` | Operator | `platformadmin.RegisterTrustedSystemService` | ✅ | ✅ `iam_platform_admin_register_trusted_system_service` ⚠ |
| `RevokeTrustedSystemService` | Operator | `platformadmin.RevokeTrustedSystemService` | ✅ | ✅ `iam_platform_admin_revoke_trusted_system_service` ⚠ |
| `JoinServiceGroup` | Operator | `platformadmin.JoinServiceGroup` | — | ✅ `iam_platform_admin_join_service_group` ⚠ |
| `LeaveServiceGroup` | Operator | `platformadmin.LeaveServiceGroup` | — | ✅ `iam_platform_admin_leave_service_group` ⚠ |
| `ListTrustedSystemServices` | Operator or trusted system service | `platformadmin.ListTrustedSystemServices` | ✅ | ✅ `iam_platform_admin_list_trusted_system_services` |
| `SetOperatorNotificationRecipient` | Operator | `platformadmin.SetOperatorNotificationRecipient` | ✅ | ✅ `iam_platform_admin_set_operator_notification_recipient` |
| `GetTrustedSystemServiceByName` | Operator or trusted system service | `platformadmin.GetTrustedSystemServiceByName` | ✅ | ✅ `iam_platform_admin_get_trusted_system_service_by_name` |
| `ListRegisteredServices` | Operator or trusted system service | `platformadmin.ListRegisteredServices` | ✅ | ✅ `iam_platform_admin_list_registered_services` |
| `GrantProjectAdminRole` | Trusted system service | `platformadmin.GrantProjectAdminRole` | ✅ | ✅ `iam_platform_admin_grant_project_admin_role` ⚠ |
| `GrantRoleToServiceGroup` | Trusted system service | `platformadmin.GrantRoleToServiceGroup` | ✅ | ✅ `iam_platform_admin_grant_role_to_service_group` ⚠ |
| `GrantRoleToProjectAgent` | Trusted system service | `platformadmin.GrantRoleToProjectAgent` | — | ✅ `iam_platform_admin_grant_role_to_project_agent` ⚠ |
| `ResolveProjectAgent` | Trusted system service | — | — | ✅ `iam_platform_admin_resolve_project_agent` |
| `CheckClusterTokenTrust` | Operator or trusted system service | `platformadmin.CheckClusterTokenTrust` | ✅ | ✅ `iam_platform_admin_check_cluster_token_trust` |
| `CreateIdentityProvider` | Operator or trusted system service | `platformadmin.CreateIdentityProvider` | ✅ | ✅ `iam_platform_admin_create_identity_provider` ⚠ |
| `UpdateIdentityProvider` | Operator or trusted system service | `platformadmin.UpdateIdentityProvider` | ✅ | ✅ `iam_platform_admin_update_identity_provider` ⚠ |
| `SetIdentityProviderEnabled` | Operator or trusted system service | `platformadmin.SetIdentityProviderEnabled` | ✅ | ✅ `iam_platform_admin_set_identity_provider_enabled` ⚠ |
| `DeleteIdentityProvider` | Operator or trusted system service | `platformadmin.DeleteIdentityProvider` | ✅ | ✅ `iam_platform_admin_delete_identity_provider` ⚠ |
| `ListIdentityProviders` | Operator or trusted system service | `platformadmin.ListIdentityProviders` | ✅ | ✅ `iam_platform_admin_list_identity_providers` |

### Manifest — `ManifestPlatformAdminService` (5)

| RPC | Authorization | SDK (operator) | CLI (`minerva-operator`) | MCP (Operator listener) |
|---|---|---|---|---|
| `CreateCommonTemplate` | Operator | — | — | ✅ `manifest_platform_admin_create_common_template` ⚠ |
| `AddCommonTemplateVersion` | Operator | — | — | ✅ `manifest_platform_admin_add_common_template_version` ⚠ |
| `ListCommonTemplates` | Operator | — | — | ✅ `manifest_platform_admin_list_common_templates` |
| `GetCommonTemplate` | Operator | — | — | ✅ `manifest_platform_admin_get_common_template` |
| `DeleteCommonTemplate` | Operator | — | — | ✅ `manifest_platform_admin_delete_common_template` ⚠ |

### Metering — `MeteringPlatformAdminService` (4)

| RPC | Authorization | SDK (operator) | CLI (`minerva-operator`) | MCP (Operator listener) |
|---|---|---|---|---|
| `GetOrganizationUsage` | Operator or trusted system service | `meteringplatform.GetOrganizationUsage` | ✅ | ✅ `metering_platform_admin_get_organization_usage` |
| `ListUsageAcrossProjects` | Operator or trusted system service | `meteringplatform.ListUsageAcrossProjects` | ✅ | ✅ `metering_platform_admin_list_usage_across_projects` |
| `ExportUsage` (server stream) | Operator or trusted system service | `meteringplatform.ExportUsage` | ✅ | — |
| `GetCollectorStatus` | Operator or trusted system service | `meteringplatform.GetCollectorStatus` | ✅ | ✅ `metering_platform_admin_get_collector_status` |

### Notification — `NotificationPlatformAdminService` (10)

| RPC | Authorization | SDK (operator) | CLI (`minerva-operator`) | MCP (Operator listener) |
|---|---|---|---|---|
| `ListNotifications` | Operator or trusted system service | `notificationplatform.ListNotifications` | ✅ | ✅ `notification_platform_admin_list_notifications` |
| `WatchNotifications` (server stream) | Operator or trusted system service | `notificationplatform.WatchNotifications` | ✅ | — |
| `MarkAsRead` | Operator or trusted system service | `notificationplatform.MarkAsRead` | ✅ | ✅ `notification_platform_admin_mark_as_read` |
| `SendNotification` | Operator or trusted system service | `notificationplatform.SendNotification` | ✅ | ✅ `notification_platform_admin_send_notification` |
| `CreateDestination` | Operator | — | — | — |
| `ListDestinations` | Operator | — | — | — |
| `GetDestination` | Operator | — | — | — |
| `UpdateDestination` | Operator | — | — | — |
| `DeleteDestination` | Operator | — | — | — |
| `TestDestination` | Operator | — | — | — |

### Organization — `OrganizationPlatformAdminService` (4)

| RPC | Authorization | SDK (operator) | CLI (`minerva-operator`) | MCP (Operator listener) |
|---|---|---|---|---|
| `CheckMembership` | Trusted system service | `organizationplatform.CheckMembership` | ✅ | ✅ `organization_platform_admin_check_membership` |
| `ListOrganizationIDsForPrincipal` | Trusted system service | `organizationplatform.ListOrganizationIDsForPrincipal` | ✅ | ✅ `organization_platform_admin_list_organization_ids_for_principal` |
| `ListMemberPrincipalIDs` | Trusted system service | `organizationplatform.ListMemberPrincipalIDs` | ✅ | ✅ `organization_platform_admin_list_member_principal_ids` |
| `EnsurePlatformOrganizationMembership` | Trusted system service | `organizationplatform.EnsurePlatformOrganizationMembership` | ✅ | ✅ `organization_platform_admin_ensure_platform_org_membership` ⚠ |

### Project — `ProjectPlatformAdminService` (19)

| RPC | Authorization | SDK (operator) | CLI (`minerva-operator`) | MCP (Operator listener) |
|---|---|---|---|---|
| `EnableCoreServicesForInternalProject` | Operator or trusted system service | `projectplatform.EnableCoreServicesForInternalProject` | ✅ | ✅ `project_platform_admin_enable_core_services_for_internal_project` |
| `GetProjectState` | Operator or trusted system service | `projectplatform.GetProjectState` | ✅ | ✅ `project_platform_admin_get_project_state` |
| `CheckTaskOpen` | Trusted system service | — | — | — |
| `FindMissingResources` | Operator or trusted system service | `projectplatform.FindMissingResources` | ✅ | ✅ `project_platform_admin_find_missing_resources` |
| `GetProjectOrganizations` | Operator or trusted system service | `projectplatform.GetProjectOrganizations` | ✅ | ✅ `project_platform_admin_get_project_organizations` |
| `ListProjectIdsByOrganization` | Trusted system service | `projectplatform.ListProjectIdsByOrganization` | — | ✅ `project_platform_admin_list_project_ids_by_organization` |
| `GetEnvironmentPlacement` | Trusted system service | — | — | ✅ `project_platform_admin_get_environment_placement` |
| `RetryProjectDeletionTask` | Operator or trusted system service | `projectplatform.RetryProjectDeletionTask` | ✅ | ✅ `project_platform_admin_retry_project_deletion_task` |
| `SkipProjectDeletionTask` | Operator or trusted system service | `projectplatform.SkipProjectDeletionTask` | ✅ | ✅ `project_platform_admin_skip_project_deletion_task` ⚠ |
| `GetProjectDeletion` | Operator or trusted system service | `projectplatform.GetProjectDeletion` | ✅ | ✅ `project_platform_admin_get_project_deletion` |
| `ListProjectDeletions` | Operator or trusted system service | `projectplatform.ListProjectDeletions` | ✅ | ✅ `project_platform_admin_list_project_deletions` |
| `ListFiringAlerts` | Operator | `projectplatform.ListFiringAlerts` | ✅ | ✅ `project_platform_admin_list_firing_alerts` |
| `ListClusters` | Operator or trusted system service | `projectplatform.ListClusters` | ✅ | ✅ `project_platform_admin_list_clusters` |
| `SetClusterState` | Operator or trusted system service | `projectplatform.SetClusterState` | ✅ | ✅ `project_platform_admin_set_cluster_state` ⚠ |
| `UpdateClusterLimits` | Operator | `projectplatform.UpdateClusterLimits` | ✅ | ✅ `project_platform_admin_update_cluster_limits` ⚠ |
| `RecordClusterVerification` | Operator or trusted system service | `projectplatform.RecordClusterVerification` | ✅ | ✅ `project_platform_admin_record_cluster_verification` ⚠ |
| `RemoveCluster` | Operator | `projectplatform.RemoveCluster` | ✅ | ✅ `project_platform_admin_remove_cluster` ⚠ |
| `ReserveQuota` | Trusted system service | `projectplatform.ReserveQuota` | ✅ | ✅ `project_platform_admin_reserve_quota` |
| `ReconcileQuota` | Trusted system service | — | — | ✅ `project_platform_admin_reconcile_quota` |

### Pub/Sub — `PubSubPlatformAdminService` (3)

| RPC | Authorization | SDK (operator) | CLI (`minerva-operator`) | MCP (Operator listener) |
|---|---|---|---|---|
| `ListAllAccounts` | Operator or trusted system service | `pubsubplatform.ListAllAccounts` | ✅ | ✅ `pub_sub_platform_admin_list_all_accounts` |
| `SuspendAccount` | Trusted system service | `pubsubplatform.SuspendAccount` | ✅ | ✅ `pub_sub_platform_admin_suspend_account` ⚠ |
| `ResumeAccount` | Trusted system service | `pubsubplatform.ResumeAccount` | ✅ | ✅ `pub_sub_platform_admin_resume_account` |

### Routing — `RoutingPlatformAdminService` (5)

| RPC | Authorization | SDK (operator) | CLI (`minerva-operator`) | MCP (Operator listener) |
|---|---|---|---|---|
| `ListAllCustomDomains` | Operator or trusted system service | `routingplatform.ListAllCustomDomains` | ✅ | ✅ `routing_platform_admin_list_all_custom_domains` |
| `ForceReleaseCustomDomain` | Operator or trusted system service | `routingplatform.ForceReleaseCustomDomain` | ✅ | ✅ `routing_platform_admin_force_release_custom_domain` ⚠ |
| `BlockHostname` | Operator or trusted system service | `routingplatform.BlockHostname` | ✅ | ✅ `routing_platform_admin_block_hostname` ⚠ |
| `UnblockHostname` | Operator or trusted system service | `routingplatform.UnblockHostname` | ✅ | ✅ `routing_platform_admin_unblock_hostname` |
| `ListBlockedHostnames` | Operator or trusted system service | `routingplatform.ListBlockedHostnames` | ✅ | ✅ `routing_platform_admin_list_blocked_hostnames` |

### Storage — `StoragePlatformAdminService` (4)

| RPC | Authorization | SDK (operator) | CLI (`minerva-operator`) | MCP (Operator listener) |
|---|---|---|---|---|
| `EnsureSystemBucket` | Trusted system service | `storageplatform.EnsureSystemBucket` | ✅ | ✅ `storage_platform_admin_ensure_system_bucket` |
| `GetSystemBucketCredentials` | Trusted system service | `storageplatform.GetSystemBucketCredentials` | ✅ | ✅ `storage_platform_admin_get_system_bucket_credentials` ⚠ |
| `ExpireSystemBucketPrefix` | Trusted system service | `storageplatform.ExpireSystemBucketPrefix` | ✅ | ✅ `storage_platform_admin_expire_system_bucket_prefix` ⚠ |
| `GetBucketReadCredentials` | Trusted system service | `storageplatform.GetBucketReadCredentials` | — | — |

## Internal service-to-service API

Called between services, by nodes and by workloads. Human-facing CLI/SDK/MCP is generally unnecessary.

### Application — `ApplicationPlatformService` (6)

| RPC | Authorization | SDK | CLI | MCP |
|---|---|---|---|---|
| `VerifyApplicationOwnership` | Operator or trusted system service | — | — | — |
| `VerifyJobOwnership` | Operator or trusted system service | — | — | — |
| `MintGitHubInstallationToken` | Trusted system service | — | — | — |
| `GetEnvironmentStatus` | Trusted system service | — | — | — |
| `SetEnvironmentSuspended` | Trusted system service | — | — | — |
| `FindWorkloadsUsingImage` | Trusted system service | — | — | — |

### Audit Log — `AuditIngestService` (1)

| RPC | Authorization | SDK | CLI | MCP |
|---|---|---|---|---|
| `RecordEvents` | Local verification of a JWT with the ingest-only audience (`service_name` claim; ADR-0050) | — | — | — |

### Function — `FunctionPlatformService` (1)

| RPC | Authorization | SDK | CLI | MCP |
|---|---|---|---|---|
| `VerifyFunctionOwnership` | Trusted system service | — | — | — |

### IAM — `IamAuthzService` (4)

| RPC | Authorization | SDK | CLI | MCP |
|---|---|---|---|---|
| `CheckPermission` | No caller authorization (internal network boundary only; ADR-0012) | `iam.CheckPermission` | — | — |
| `CheckPermissions` | No caller authorization (internal network boundary only; ADR-0012) | `iam.CheckPermissions` | — | — |
| `CheckPermissionForPrincipals` | No caller authorization (internal network boundary only; ADR-0012) | — | — | — |
| `ListEffectivePermissions` | No caller authorization (internal network boundary only; ADR-0012) | `iam.ListEffectivePermissions` | — | — |

### IAM — `IamWorkloadIdentityService` (1)

| RPC | Authorization | SDK | CLI | MCP |
|---|---|---|---|---|
| `ExchangeWorkloadIdentityToken` | Verification of a projected ServiceAccount token (WorkloadIdentityBinding) | — | — | — |

### Metering — `UsageSourceService` (3)

| RPC | Authorization | SDK | CLI | MCP |
|---|---|---|---|---|
| `ListSupportedMeters` | Trusted system service | — | — | — |
| `GetSnapshot` | Trusted system service | — | — | — |
| `GetIntervalUsage` | Trusted system service | — | — | — |

### Notification — `NotificationIngestService` (1)

| RPC | Authorization | SDK | CLI | MCP |
|---|---|---|---|---|
| `PublishEvents` | Local verification of a JWT with the ingest-only audience (`service_name` claim; ADR-0050) | — | — | — |

### Secret — `SecretPlatformService` (1)

| RPC | Authorization | SDK | CLI | MCP |
|---|---|---|---|---|
| `AccessSecretVersionOnBehalf` | Trusted system service (`config`). Checks IAM permission `secret.versions.access` with the forwarded user token | — | — | — |

### ServiceOperator (common) — `ServiceOperatorService` (5)

| RPC | Authorization | SDK | CLI | MCP |
|---|---|---|---|---|
| `DescribeCatalog` | Operator or trusted system service | — | — | — |
| `OnProjectServiceEnabled` | Trusted system service | — | — | — |
| `OnProjectDeleted` | Trusted system service | — | — | — |
| `OnEnvironmentDeleted` | Trusted system service | — | — | — |
| `OnTaskClosed` | Trusted system service | — | — | — |
<!-- END GENERATED:tables -->

## Regenerating

The summary table and the per-RPC tables (the parts between `<!-- BEGIN/END GENERATED -->`) are produced by [scripts/gen-rpc-reference.py](../../scripts/gen-rpc-reference.py) (Python 3, standard library only). Run it again after adding RPCs, SDK, CLI or MCP. The findings and the reading guide are hand-written, so the script does not touch them.

```sh
python3 scripts/gen-rpc-reference.py          # update docs/guides/rpc-reference.md
python3 scripts/gen-rpc-reference.py --check  # exit non-zero if stale (for CI)
```

- RPCs, streaming kind, MCP annotation: `proto/paas/**/*.proto`
- Authorization: calls to `requirePermission` / `RequireOperator` / `RequireTrustedSystemService` and the like in the handler bodies (`services/**`). Delegated helpers (`authorizeJobs`, `requireGroupPermission` and so on) are followed to their definitions and classified. RPCs whose check is not visible from the handler (delegated to a service layer or interceptor) are written into `OVERRIDES` in the script after reading the code
- SDK: public methods in `sdk/go/**` that call an RPC of a generated client
- CLI: whether `cli/pkg/**` and `cli-operator/internal/**` call the above SDK methods (including method expressions `(*pkg.Client).Method`)
- MCP: tool names derived from the annotations. Confirmed to match the 266 entries (186 tenant + 80 operator-only) in `web/packages/docs-content/generated/mcp/` produced by `make docs`

When the script cannot classify the authorization of a new RPC, it prints `??` and exits with an error. Read that RPC's handler and fix the decision in `authorization()` or add it to `OVERRIDES`.
