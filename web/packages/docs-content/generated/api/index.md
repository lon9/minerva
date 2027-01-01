# Protocol Documentation
<a name="top"></a>

## Table of Contents

- [paas/api/v1/options.proto](#paas_api_v1_options-proto)
    - [File-level Extensions](#paas_api_v1_options-proto-extensions)
    - [File-level Extensions](#paas_api_v1_options-proto-extensions)
  
- [paas/common/v1/status.proto](#paas_common_v1_status-proto)
    - [ResourceStatus](#paas-common-v1-ResourceStatus)
  
    - [ResourcePhase](#paas-common-v1-ResourcePhase)
  
- [paas/mcp/v1/annotations.proto](#paas_mcp_v1_annotations-proto)
    - [FieldOptions](#paas-mcp-v1-FieldOptions)
    - [ToolOptions](#paas-mcp-v1-ToolOptions)
  
    - [File-level Extensions](#paas_mcp_v1_annotations-proto-extensions)
    - [File-level Extensions](#paas_mcp_v1_annotations-proto-extensions)
  
- [paas/ai/v1/ai.proto](#paas_ai_v1_ai-proto)
    - [AiCredential](#paas-ai-v1-AiCredential)
    - [AiRun](#paas-ai-v1-AiRun)
    - [AiUsageDay](#paas-ai-v1-AiUsageDay)
    - [AnalyzeFailureEvidence](#paas-ai-v1-AnalyzeFailureEvidence)
    - [AnalyzeFailureRequest](#paas-ai-v1-AnalyzeFailureRequest)
    - [AnalyzeFailureResult](#paas-ai-v1-AnalyzeFailureResult)
    - [ChatDone](#paas-ai-v1-ChatDone)
    - [ChatEvent](#paas-ai-v1-ChatEvent)
    - [ChatMessage](#paas-ai-v1-ChatMessage)
    - [ChatRequest](#paas-ai-v1-ChatRequest)
    - [ChatToolCall](#paas-ai-v1-ChatToolCall)
    - [ChatToolResult](#paas-ai-v1-ChatToolResult)
    - [CreateAiCredentialRequest](#paas-ai-v1-CreateAiCredentialRequest)
    - [DeleteAiCredentialRequest](#paas-ai-v1-DeleteAiCredentialRequest)
    - [DeleteAiCredentialResponse](#paas-ai-v1-DeleteAiCredentialResponse)
    - [DesignArchitectureRequest](#paas-ai-v1-DesignArchitectureRequest)
    - [DesignArchitectureResult](#paas-ai-v1-DesignArchitectureResult)
    - [DesignPlanEntry](#paas-ai-v1-DesignPlanEntry)
    - [GetAiCredentialRequest](#paas-ai-v1-GetAiCredentialRequest)
    - [GetAiRunRequest](#paas-ai-v1-GetAiRunRequest)
    - [GetAiUsageRequest](#paas-ai-v1-GetAiUsageRequest)
    - [GetAiUsageResponse](#paas-ai-v1-GetAiUsageResponse)
    - [GetEffectiveAiCredentialRequest](#paas-ai-v1-GetEffectiveAiCredentialRequest)
    - [GetEffectiveAiCredentialResponse](#paas-ai-v1-GetEffectiveAiCredentialResponse)
    - [ListAiCredentialsRequest](#paas-ai-v1-ListAiCredentialsRequest)
    - [ListAiCredentialsResponse](#paas-ai-v1-ListAiCredentialsResponse)
    - [SetAiCredentialEnabledRequest](#paas-ai-v1-SetAiCredentialEnabledRequest)
    - [UpdateAiCredentialRequest](#paas-ai-v1-UpdateAiCredentialRequest)
    - [VerifyAiCredentialRequest](#paas-ai-v1-VerifyAiCredentialRequest)
  
    - [AiCredentialScope](#paas-ai-v1-AiCredentialScope)
    - [AiProvider](#paas-ai-v1-AiProvider)
    - [ChatRole](#paas-ai-v1-ChatRole)
  
    - [AiService](#paas-ai-v1-AiService)
  
- [paas/application/v1/volume.proto](#paas_application_v1_volume-proto)
    - [CreateVolumeRequest](#paas-application-v1-CreateVolumeRequest)
    - [DeleteVolumeRequest](#paas-application-v1-DeleteVolumeRequest)
    - [DeleteVolumeResponse](#paas-application-v1-DeleteVolumeResponse)
    - [GetVolumeRequest](#paas-application-v1-GetVolumeRequest)
    - [ListVolumesRequest](#paas-application-v1-ListVolumesRequest)
    - [ListVolumesResponse](#paas-application-v1-ListVolumesResponse)
    - [UpdateVolumeRequest](#paas-application-v1-UpdateVolumeRequest)
    - [Volume](#paas-application-v1-Volume)
    - [VolumeMount](#paas-application-v1-VolumeMount)
  
    - [VolumeAccessMode](#paas-application-v1-VolumeAccessMode)
  
    - [VolumeService](#paas-application-v1-VolumeService)
  
- [paas/application/v1/application.proto](#paas_application_v1_application-proto)
    - [Application](#paas-application-v1-Application)
    - [Application.LabelsEntry](#paas-application-v1-Application-LabelsEntry)
    - [ApplicationCondition](#paas-application-v1-ApplicationCondition)
    - [AutoBuildSettings](#paas-application-v1-AutoBuildSettings)
    - [CreateApplicationRequest](#paas-application-v1-CreateApplicationRequest)
    - [CreateApplicationRequest.LabelsEntry](#paas-application-v1-CreateApplicationRequest-LabelsEntry)
    - [DeleteApplicationRequest](#paas-application-v1-DeleteApplicationRequest)
    - [DeleteApplicationResponse](#paas-application-v1-DeleteApplicationResponse)
    - [GetApplicationRequest](#paas-application-v1-GetApplicationRequest)
    - [GetAutoActivateRequest](#paas-application-v1-GetAutoActivateRequest)
    - [GetAutoActivateResponse](#paas-application-v1-GetAutoActivateResponse)
    - [ListApplicationsRequest](#paas-application-v1-ListApplicationsRequest)
    - [ListApplicationsResponse](#paas-application-v1-ListApplicationsResponse)
    - [ResourceQuantities](#paas-application-v1-ResourceQuantities)
    - [ResourceRequirements](#paas-application-v1-ResourceRequirements)
    - [ResumeApplicationRequest](#paas-application-v1-ResumeApplicationRequest)
    - [RotateWebhookSecretRequest](#paas-application-v1-RotateWebhookSecretRequest)
    - [RotateWebhookSecretResponse](#paas-application-v1-RotateWebhookSecretResponse)
    - [ScalingPolicy](#paas-application-v1-ScalingPolicy)
    - [SetAutoActivateRequest](#paas-application-v1-SetAutoActivateRequest)
    - [SetAutoActivateResponse](#paas-application-v1-SetAutoActivateResponse)
    - [SuspendApplicationRequest](#paas-application-v1-SuspendApplicationRequest)
    - [UpdateApplicationRequest](#paas-application-v1-UpdateApplicationRequest)
  
    - [ApplicationAuth](#paas-application-v1-ApplicationAuth)
    - [ApplicationKind](#paas-application-v1-ApplicationKind)
    - [ScalingMetric](#paas-application-v1-ScalingMetric)
  
    - [ApplicationService](#paas-application-v1-ApplicationService)
  
- [paas/application/v1/git_credential.proto](#paas_application_v1_git_credential-proto)
    - [CreateGitCredentialRequest](#paas-application-v1-CreateGitCredentialRequest)
    - [DeleteGitCredentialRequest](#paas-application-v1-DeleteGitCredentialRequest)
    - [DeleteGitCredentialResponse](#paas-application-v1-DeleteGitCredentialResponse)
    - [GetGitCredentialRequest](#paas-application-v1-GetGitCredentialRequest)
    - [GitCredential](#paas-application-v1-GitCredential)
    - [GitCredentialSecret](#paas-application-v1-GitCredentialSecret)
    - [GitHubRepositoryRef](#paas-application-v1-GitHubRepositoryRef)
    - [ListGitCredentialsRequest](#paas-application-v1-ListGitCredentialsRequest)
    - [ListGitCredentialsResponse](#paas-application-v1-ListGitCredentialsResponse)
  
    - [GitCredentialType](#paas-application-v1-GitCredentialType)
  
    - [GitCredentialService](#paas-application-v1-GitCredentialService)
  
- [paas/application/v1/github_app.proto](#paas_application_v1_github_app-proto)
    - [CompleteGitHubInstallationRequest](#paas-application-v1-CompleteGitHubInstallationRequest)
    - [DeleteGitHubInstallationRequest](#paas-application-v1-DeleteGitHubInstallationRequest)
    - [DeleteGitHubInstallationResponse](#paas-application-v1-DeleteGitHubInstallationResponse)
    - [GetGitHubInstallUrlRequest](#paas-application-v1-GetGitHubInstallUrlRequest)
    - [GetGitHubInstallUrlResponse](#paas-application-v1-GetGitHubInstallUrlResponse)
    - [GitHubInstallation](#paas-application-v1-GitHubInstallation)
    - [GitHubRepository](#paas-application-v1-GitHubRepository)
    - [ListGitHubInstallationsRequest](#paas-application-v1-ListGitHubInstallationsRequest)
    - [ListGitHubInstallationsResponse](#paas-application-v1-ListGitHubInstallationsResponse)
    - [ListGitHubRepositoriesRequest](#paas-application-v1-ListGitHubRepositoriesRequest)
    - [ListGitHubRepositoriesResponse](#paas-application-v1-ListGitHubRepositoriesResponse)
  
    - [GitHubInstallationState](#paas-application-v1-GitHubInstallationState)
  
    - [GitHubAppService](#paas-application-v1-GitHubAppService)
  
- [paas/application/v1/job.proto](#paas_application_v1_job-proto)
    - [CreateJobRequest](#paas-application-v1-CreateJobRequest)
    - [CreateJobRequest.LabelsEntry](#paas-application-v1-CreateJobRequest-LabelsEntry)
    - [DeleteJobRequest](#paas-application-v1-DeleteJobRequest)
    - [DeleteJobResponse](#paas-application-v1-DeleteJobResponse)
    - [EnvVar](#paas-application-v1-EnvVar)
    - [GetJobRequest](#paas-application-v1-GetJobRequest)
    - [Job](#paas-application-v1-Job)
    - [Job.LabelsEntry](#paas-application-v1-Job-LabelsEntry)
    - [JobCondition](#paas-application-v1-JobCondition)
    - [JobContainer](#paas-application-v1-JobContainer)
    - [JobRun](#paas-application-v1-JobRun)
    - [JobSettings](#paas-application-v1-JobSettings)
    - [ListJobRunsRequest](#paas-application-v1-ListJobRunsRequest)
    - [ListJobRunsResponse](#paas-application-v1-ListJobRunsResponse)
    - [ListJobsRequest](#paas-application-v1-ListJobsRequest)
    - [ListJobsResponse](#paas-application-v1-ListJobsResponse)
    - [RunJobRequest](#paas-application-v1-RunJobRequest)
    - [RunJobResponse](#paas-application-v1-RunJobResponse)
    - [UpdateJobRequest](#paas-application-v1-UpdateJobRequest)
  
    - [JobConcurrencyPolicy](#paas-application-v1-JobConcurrencyPolicy)
    - [JobRunTrigger](#paas-application-v1-JobRunTrigger)
  
    - [JobService](#paas-application-v1-JobService)
  
- [paas/audit/v1/audit.proto](#paas_audit_v1_audit-proto)
    - [ArchiveSigningKey](#paas-audit-v1-ArchiveSigningKey)
    - [AuditEvent](#paas-audit-v1-AuditEvent)
    - [GetArchiveSigningKeysRequest](#paas-audit-v1-GetArchiveSigningKeysRequest)
    - [GetArchiveSigningKeysResponse](#paas-audit-v1-GetArchiveSigningKeysResponse)
    - [GetAuditEventRequest](#paas-audit-v1-GetAuditEventRequest)
    - [GetRetentionPolicyRequest](#paas-audit-v1-GetRetentionPolicyRequest)
    - [ListAuditEventsRequest](#paas-audit-v1-ListAuditEventsRequest)
    - [ListAuditEventsResponse](#paas-audit-v1-ListAuditEventsResponse)
    - [RetentionPolicy](#paas-audit-v1-RetentionPolicy)
    - [UpdateRetentionPolicyRequest](#paas-audit-v1-UpdateRetentionPolicyRequest)
  
    - [ActorType](#paas-audit-v1-ActorType)
    - [Outcome](#paas-audit-v1-Outcome)
    - [RetentionClass](#paas-audit-v1-RetentionClass)
  
    - [AuditService](#paas-audit-v1-AuditService)
  
- [paas/audit/v1/audit_ingest.proto](#paas_audit_v1_audit_ingest-proto)
    - [EventResult](#paas-audit-v1-EventResult)
    - [RecordEventsRequest](#paas-audit-v1-RecordEventsRequest)
    - [RecordEventsResponse](#paas-audit-v1-RecordEventsResponse)
  
    - [EventStatus](#paas-audit-v1-EventStatus)
  
    - [AuditIngestService](#paas-audit-v1-AuditIngestService)
  
- [paas/build/v1/build.proto](#paas_build_v1_build-proto)
    - [Build](#paas-build-v1-Build)
    - [BuildCondition](#paas-build-v1-BuildCondition)
    - [BuildSource](#paas-build-v1-BuildSource)
    - [CancelBuildRequest](#paas-build-v1-CancelBuildRequest)
    - [CreateSourceUploadRequest](#paas-build-v1-CreateSourceUploadRequest)
    - [FollowBuildLogsRequest](#paas-build-v1-FollowBuildLogsRequest)
    - [FollowBuildLogsResponse](#paas-build-v1-FollowBuildLogsResponse)
    - [GetBuildLogsRequest](#paas-build-v1-GetBuildLogsRequest)
    - [GetBuildLogsResponse](#paas-build-v1-GetBuildLogsResponse)
    - [GetBuildRequest](#paas-build-v1-GetBuildRequest)
    - [GitSource](#paas-build-v1-GitSource)
    - [InlineFile](#paas-build-v1-InlineFile)
    - [InlineSource](#paas-build-v1-InlineSource)
    - [ListBuildsRequest](#paas-build-v1-ListBuildsRequest)
    - [ListBuildsResponse](#paas-build-v1-ListBuildsResponse)
    - [SourceUpload](#paas-build-v1-SourceUpload)
    - [TriggerBuildRequest](#paas-build-v1-TriggerBuildRequest)
  
    - [Builder](#paas-build-v1-Builder)
  
    - [BuildService](#paas-build-v1-BuildService)
  
- [paas/common/v1/limits.proto](#paas_common_v1_limits-proto)
    - [ResourceLimit](#paas-common-v1-ResourceLimit)
  
- [paas/config/v1/config.proto](#paas_config_v1_config-proto)
    - [ConfigRevision](#paas-config-v1-ConfigRevision)
    - [ConfigRevision.DataEntry](#paas-config-v1-ConfigRevision-DataEntry)
    - [CreateConfigRevisionRequest](#paas-config-v1-CreateConfigRevisionRequest)
    - [CreateConfigRevisionRequest.DataEntry](#paas-config-v1-CreateConfigRevisionRequest-DataEntry)
    - [DatabaseRef](#paas-config-v1-DatabaseRef)
    - [DeleteConfigRevisionRequest](#paas-config-v1-DeleteConfigRevisionRequest)
    - [DeleteConfigRevisionResponse](#paas-config-v1-DeleteConfigRevisionResponse)
    - [GetConfigRevisionRequest](#paas-config-v1-GetConfigRevisionRequest)
    - [KVRef](#paas-config-v1-KVRef)
    - [ListConfigRevisionsRequest](#paas-config-v1-ListConfigRevisionsRequest)
    - [ListConfigRevisionsResponse](#paas-config-v1-ListConfigRevisionsResponse)
    - [SecretRef](#paas-config-v1-SecretRef)
  
    - [ConfigService](#paas-config-v1-ConfigService)
  
- [paas/database/v1/database.proto](#paas_database_v1_database-proto)
    - [Backup](#paas-database-v1-Backup)
    - [ConnectionInfo](#paas-database-v1-ConnectionInfo)
    - [CreateDatabaseRequest](#paas-database-v1-CreateDatabaseRequest)
    - [CreateDatabaseRequest.LabelsEntry](#paas-database-v1-CreateDatabaseRequest-LabelsEntry)
    - [Database](#paas-database-v1-Database)
    - [Database.LabelsEntry](#paas-database-v1-Database-LabelsEntry)
    - [DatabaseCredentials](#paas-database-v1-DatabaseCredentials)
    - [DatabaseEndpoint](#paas-database-v1-DatabaseEndpoint)
    - [DatabaseStatus](#paas-database-v1-DatabaseStatus)
    - [DatabaseUsage](#paas-database-v1-DatabaseUsage)
    - [DeleteDatabaseRequest](#paas-database-v1-DeleteDatabaseRequest)
    - [DeleteDatabaseResponse](#paas-database-v1-DeleteDatabaseResponse)
    - [GetConnectionInfoRequest](#paas-database-v1-GetConnectionInfoRequest)
    - [GetDatabaseRequest](#paas-database-v1-GetDatabaseRequest)
    - [GetLimitsRequest](#paas-database-v1-GetLimitsRequest)
    - [GetLimitsResponse](#paas-database-v1-GetLimitsResponse)
    - [GetUsageRequest](#paas-database-v1-GetUsageRequest)
    - [ListBackupsRequest](#paas-database-v1-ListBackupsRequest)
    - [ListBackupsResponse](#paas-database-v1-ListBackupsResponse)
    - [ListDatabasesRequest](#paas-database-v1-ListDatabasesRequest)
    - [ListDatabasesResponse](#paas-database-v1-ListDatabasesResponse)
    - [ListRestorePointsRequest](#paas-database-v1-ListRestorePointsRequest)
    - [ReadDatabaseCredentialsRequest](#paas-database-v1-ReadDatabaseCredentialsRequest)
    - [RestoreFrom](#paas-database-v1-RestoreFrom)
    - [RestorePoints](#paas-database-v1-RestorePoints)
    - [RotateDatabaseCredentialsRequest](#paas-database-v1-RotateDatabaseCredentialsRequest)
    - [RotateDatabaseCredentialsResponse](#paas-database-v1-RotateDatabaseCredentialsResponse)
    - [StartDatabaseRequest](#paas-database-v1-StartDatabaseRequest)
    - [StopDatabaseRequest](#paas-database-v1-StopDatabaseRequest)
    - [TriggerBackupRequest](#paas-database-v1-TriggerBackupRequest)
    - [UpdateDatabaseRequest](#paas-database-v1-UpdateDatabaseRequest)
  
    - [DatabaseEngine](#paas-database-v1-DatabaseEngine)
    - [DatabasePlan](#paas-database-v1-DatabasePlan)
  
    - [DatabaseService](#paas-database-v1-DatabaseService)
  
- [paas/events/v1/project_services.proto](#paas_events_v1_project_services-proto)
    - [ProjectServicesChanged](#paas-events-v1-ProjectServicesChanged)
  
- [paas/events/v1/project_state.proto](#paas_events_v1_project_state-proto)
    - [ProjectStateChanged](#paas-events-v1-ProjectStateChanged)
  
    - [ProjectLifecycleState](#paas-events-v1-ProjectLifecycleState)
  
- [paas/function/v1/function.proto](#paas_function_v1_function-proto)
    - [ActivateFunctionVersionRequest](#paas-function-v1-ActivateFunctionVersionRequest)
    - [CreateFunctionRequest](#paas-function-v1-CreateFunctionRequest)
    - [CreateFunctionRequest.LabelsEntry](#paas-function-v1-CreateFunctionRequest-LabelsEntry)
    - [CreateFunctionVersionRequest](#paas-function-v1-CreateFunctionVersionRequest)
    - [DeleteFunctionRequest](#paas-function-v1-DeleteFunctionRequest)
    - [DeleteFunctionResponse](#paas-function-v1-DeleteFunctionResponse)
    - [DeployFunctionRequest](#paas-function-v1-DeployFunctionRequest)
    - [DeployFunctionResponse](#paas-function-v1-DeployFunctionResponse)
    - [Function](#paas-function-v1-Function)
    - [Function.LabelsEntry](#paas-function-v1-Function-LabelsEntry)
    - [FunctionCondition](#paas-function-v1-FunctionCondition)
    - [FunctionContainer](#paas-function-v1-FunctionContainer)
    - [FunctionScaling](#paas-function-v1-FunctionScaling)
    - [FunctionSchedule](#paas-function-v1-FunctionSchedule)
    - [FunctionSchedule.HeadersEntry](#paas-function-v1-FunctionSchedule-HeadersEntry)
    - [FunctionSettings](#paas-function-v1-FunctionSettings)
    - [FunctionTrigger](#paas-function-v1-FunctionTrigger)
    - [FunctionTriggerStatus](#paas-function-v1-FunctionTriggerStatus)
    - [FunctionVersion](#paas-function-v1-FunctionVersion)
    - [GetFunctionRequest](#paas-function-v1-GetFunctionRequest)
    - [GetFunctionSourceRequest](#paas-function-v1-GetFunctionSourceRequest)
    - [GetFunctionSourceResponse](#paas-function-v1-GetFunctionSourceResponse)
    - [GetFunctionVersionRequest](#paas-function-v1-GetFunctionVersionRequest)
    - [InvokeFunctionRequest](#paas-function-v1-InvokeFunctionRequest)
    - [InvokeFunctionRequest.HeadersEntry](#paas-function-v1-InvokeFunctionRequest-HeadersEntry)
    - [InvokeFunctionResponse](#paas-function-v1-InvokeFunctionResponse)
    - [InvokeFunctionResponse.HeadersEntry](#paas-function-v1-InvokeFunctionResponse-HeadersEntry)
    - [ListFunctionVersionsRequest](#paas-function-v1-ListFunctionVersionsRequest)
    - [ListFunctionVersionsResponse](#paas-function-v1-ListFunctionVersionsResponse)
    - [ListFunctionsRequest](#paas-function-v1-ListFunctionsRequest)
    - [ListFunctionsResponse](#paas-function-v1-ListFunctionsResponse)
    - [UpdateFunctionRequest](#paas-function-v1-UpdateFunctionRequest)
  
    - [FunctionAuth](#paas-function-v1-FunctionAuth)
    - [FunctionTriggerType](#paas-function-v1-FunctionTriggerType)
  
    - [FunctionService](#paas-function-v1-FunctionService)
  
- [paas/iam/v1/common.proto](#paas_iam_v1_common-proto)
    - [AccessRequest](#paas-iam-v1-AccessRequest)
    - [Group](#paas-iam-v1-Group)
    - [Principal](#paas-iam-v1-Principal)
    - [Role](#paas-iam-v1-Role)
    - [Role.LabelsEntry](#paas-iam-v1-Role-LabelsEntry)
    - [RoleBinding](#paas-iam-v1-RoleBinding)
    - [ServiceAccount](#paas-iam-v1-ServiceAccount)
    - [ServiceAccount.LabelsEntry](#paas-iam-v1-ServiceAccount-LabelsEntry)
    - [User](#paas-iam-v1-User)
  
    - [AccessRequestStatus](#paas-iam-v1-AccessRequestStatus)
    - [PrincipalType](#paas-iam-v1-PrincipalType)
    - [RoleType](#paas-iam-v1-RoleType)
  
- [paas/iam/v1/iam_admin.proto](#paas_iam_v1_iam_admin-proto)
    - [AddGroupMemberRequest](#paas-iam-v1-AddGroupMemberRequest)
    - [AddGroupMemberResponse](#paas-iam-v1-AddGroupMemberResponse)
    - [ApproveAccessRequestRequest](#paas-iam-v1-ApproveAccessRequestRequest)
    - [CreateCustomRoleRequest](#paas-iam-v1-CreateCustomRoleRequest)
    - [CreateCustomRoleRequest.LabelsEntry](#paas-iam-v1-CreateCustomRoleRequest-LabelsEntry)
    - [CreateGroupRequest](#paas-iam-v1-CreateGroupRequest)
    - [CreateRoleBindingRequest](#paas-iam-v1-CreateRoleBindingRequest)
    - [CreateServiceAccountRequest](#paas-iam-v1-CreateServiceAccountRequest)
    - [CreateServiceAccountRequest.LabelsEntry](#paas-iam-v1-CreateServiceAccountRequest-LabelsEntry)
    - [CreateServiceAccountResponse](#paas-iam-v1-CreateServiceAccountResponse)
    - [CreateWorkloadIdentityBindingRequest](#paas-iam-v1-CreateWorkloadIdentityBindingRequest)
    - [DeleteCustomRoleRequest](#paas-iam-v1-DeleteCustomRoleRequest)
    - [DeleteCustomRoleResponse](#paas-iam-v1-DeleteCustomRoleResponse)
    - [DeleteGroupRequest](#paas-iam-v1-DeleteGroupRequest)
    - [DeleteGroupResponse](#paas-iam-v1-DeleteGroupResponse)
    - [DeleteMcpClientRequest](#paas-iam-v1-DeleteMcpClientRequest)
    - [DeleteMcpClientResponse](#paas-iam-v1-DeleteMcpClientResponse)
    - [DeleteRoleBindingRequest](#paas-iam-v1-DeleteRoleBindingRequest)
    - [DeleteRoleBindingResponse](#paas-iam-v1-DeleteRoleBindingResponse)
    - [DeleteServiceAccountRequest](#paas-iam-v1-DeleteServiceAccountRequest)
    - [DeleteServiceAccountResponse](#paas-iam-v1-DeleteServiceAccountResponse)
    - [DeleteWorkloadIdentityBindingRequest](#paas-iam-v1-DeleteWorkloadIdentityBindingRequest)
    - [DeleteWorkloadIdentityBindingResponse](#paas-iam-v1-DeleteWorkloadIdentityBindingResponse)
    - [GetCurrentUserRequest](#paas-iam-v1-GetCurrentUserRequest)
    - [GetGroupRequest](#paas-iam-v1-GetGroupRequest)
    - [GetRoleRequest](#paas-iam-v1-GetRoleRequest)
    - [GetServiceAccountRequest](#paas-iam-v1-GetServiceAccountRequest)
    - [ListAccessRequestsRequest](#paas-iam-v1-ListAccessRequestsRequest)
    - [ListAccessRequestsResponse](#paas-iam-v1-ListAccessRequestsResponse)
    - [ListGroupMembersRequest](#paas-iam-v1-ListGroupMembersRequest)
    - [ListGroupMembersResponse](#paas-iam-v1-ListGroupMembersResponse)
    - [ListGroupsRequest](#paas-iam-v1-ListGroupsRequest)
    - [ListGroupsResponse](#paas-iam-v1-ListGroupsResponse)
    - [ListMcpClientsRequest](#paas-iam-v1-ListMcpClientsRequest)
    - [ListMcpClientsResponse](#paas-iam-v1-ListMcpClientsResponse)
    - [ListPermissionsRequest](#paas-iam-v1-ListPermissionsRequest)
    - [ListPermissionsResponse](#paas-iam-v1-ListPermissionsResponse)
    - [ListRoleBindingsRequest](#paas-iam-v1-ListRoleBindingsRequest)
    - [ListRoleBindingsResponse](#paas-iam-v1-ListRoleBindingsResponse)
    - [ListRolesRequest](#paas-iam-v1-ListRolesRequest)
    - [ListRolesResponse](#paas-iam-v1-ListRolesResponse)
    - [ListServiceAccountPermissionsRequest](#paas-iam-v1-ListServiceAccountPermissionsRequest)
    - [ListServiceAccountPermissionsResponse](#paas-iam-v1-ListServiceAccountPermissionsResponse)
    - [ListServiceAccountsRequest](#paas-iam-v1-ListServiceAccountsRequest)
    - [ListServiceAccountsResponse](#paas-iam-v1-ListServiceAccountsResponse)
    - [ListUsersRequest](#paas-iam-v1-ListUsersRequest)
    - [ListUsersResponse](#paas-iam-v1-ListUsersResponse)
    - [ListWorkloadIdentityBindingsRequest](#paas-iam-v1-ListWorkloadIdentityBindingsRequest)
    - [ListWorkloadIdentityBindingsResponse](#paas-iam-v1-ListWorkloadIdentityBindingsResponse)
    - [McpClient](#paas-iam-v1-McpClient)
    - [Permission](#paas-iam-v1-Permission)
    - [RejectAccessRequestRequest](#paas-iam-v1-RejectAccessRequestRequest)
    - [RemoveGroupMemberRequest](#paas-iam-v1-RemoveGroupMemberRequest)
    - [RemoveGroupMemberResponse](#paas-iam-v1-RemoveGroupMemberResponse)
    - [RotateServiceAccountKeyRequest](#paas-iam-v1-RotateServiceAccountKeyRequest)
    - [RotateServiceAccountKeyResponse](#paas-iam-v1-RotateServiceAccountKeyResponse)
    - [UpdateCustomRoleRequest](#paas-iam-v1-UpdateCustomRoleRequest)
    - [WorkloadIdentityBinding](#paas-iam-v1-WorkloadIdentityBinding)
  
    - [IamAdminService](#paas-iam-v1-IamAdminService)
  
- [paas/iam/v1/iam_authz.proto](#paas_iam_v1_iam_authz-proto)
    - [CheckPermissionForPrincipalsRequest](#paas-iam-v1-CheckPermissionForPrincipalsRequest)
    - [CheckPermissionForPrincipalsResponse](#paas-iam-v1-CheckPermissionForPrincipalsResponse)
    - [CheckPermissionForPrincipalsResponse.AllowedEntry](#paas-iam-v1-CheckPermissionForPrincipalsResponse-AllowedEntry)
    - [CheckPermissionRequest](#paas-iam-v1-CheckPermissionRequest)
    - [CheckPermissionResponse](#paas-iam-v1-CheckPermissionResponse)
    - [CheckPermissionsRequest](#paas-iam-v1-CheckPermissionsRequest)
    - [CheckPermissionsResponse](#paas-iam-v1-CheckPermissionsResponse)
    - [CheckPermissionsResponse.AllowedEntry](#paas-iam-v1-CheckPermissionsResponse-AllowedEntry)
    - [ListEffectivePermissionsRequest](#paas-iam-v1-ListEffectivePermissionsRequest)
    - [ListEffectivePermissionsResponse](#paas-iam-v1-ListEffectivePermissionsResponse)
  
    - [DenyReason](#paas-iam-v1-DenyReason)
  
    - [IamAuthzService](#paas-iam-v1-IamAuthzService)
  
- [paas/iam/v1/iam_workload_identity.proto](#paas_iam_v1_iam_workload_identity-proto)
    - [ExchangeWorkloadIdentityTokenRequest](#paas-iam-v1-ExchangeWorkloadIdentityTokenRequest)
    - [ExchangeWorkloadIdentityTokenResponse](#paas-iam-v1-ExchangeWorkloadIdentityTokenResponse)
  
    - [IamWorkloadIdentityService](#paas-iam-v1-IamWorkloadIdentityService)
  
- [paas/kv/v1/kv.proto](#paas_kv_v1_kv-proto)
    - [ConnectionInfo](#paas-kv-v1-ConnectionInfo)
    - [CreateKVStoreRequest](#paas-kv-v1-CreateKVStoreRequest)
    - [CreateKVStoreRequest.LabelsEntry](#paas-kv-v1-CreateKVStoreRequest-LabelsEntry)
    - [DeleteKVStoreRequest](#paas-kv-v1-DeleteKVStoreRequest)
    - [DeleteKVStoreResponse](#paas-kv-v1-DeleteKVStoreResponse)
    - [GetConnectionInfoRequest](#paas-kv-v1-GetConnectionInfoRequest)
    - [GetKVStoreRequest](#paas-kv-v1-GetKVStoreRequest)
    - [KVCredentials](#paas-kv-v1-KVCredentials)
    - [KVEndpoint](#paas-kv-v1-KVEndpoint)
    - [KVStatus](#paas-kv-v1-KVStatus)
    - [KVStore](#paas-kv-v1-KVStore)
    - [KVStore.LabelsEntry](#paas-kv-v1-KVStore-LabelsEntry)
    - [ListKVStoresRequest](#paas-kv-v1-ListKVStoresRequest)
    - [ListKVStoresResponse](#paas-kv-v1-ListKVStoresResponse)
    - [ReadKVCredentialsRequest](#paas-kv-v1-ReadKVCredentialsRequest)
    - [RotateKVCredentialsRequest](#paas-kv-v1-RotateKVCredentialsRequest)
    - [RotateKVCredentialsResponse](#paas-kv-v1-RotateKVCredentialsResponse)
    - [StartKVStoreRequest](#paas-kv-v1-StartKVStoreRequest)
    - [StopKVStoreRequest](#paas-kv-v1-StopKVStoreRequest)
    - [UpdateKVStoreRequest](#paas-kv-v1-UpdateKVStoreRequest)
  
    - [KVEvictionPolicy](#paas-kv-v1-KVEvictionPolicy)
    - [KVPlan](#paas-kv-v1-KVPlan)
  
    - [KVService](#paas-kv-v1-KVService)
  
- [paas/manifest/v1/manifest.proto](#paas_manifest_v1_manifest-proto)
    - [AddTemplateVersionRequest](#paas-manifest-v1-AddTemplateVersionRequest)
    - [ApplyFinished](#paas-manifest-v1-ApplyFinished)
    - [ApplyHeartbeat](#paas-manifest-v1-ApplyHeartbeat)
    - [ApplyManifestRequest](#paas-manifest-v1-ApplyManifestRequest)
    - [ApplyManifestResponse](#paas-manifest-v1-ApplyManifestResponse)
    - [ApplyStarted](#paas-manifest-v1-ApplyStarted)
    - [CreateTemplateRequest](#paas-manifest-v1-CreateTemplateRequest)
    - [DeleteTemplateRequest](#paas-manifest-v1-DeleteTemplateRequest)
    - [DeleteTemplateResponse](#paas-manifest-v1-DeleteTemplateResponse)
    - [GetTemplateRequest](#paas-manifest-v1-GetTemplateRequest)
    - [GetTemplateResponse](#paas-manifest-v1-GetTemplateResponse)
    - [ListTemplatesRequest](#paas-manifest-v1-ListTemplatesRequest)
    - [ListTemplatesResponse](#paas-manifest-v1-ListTemplatesResponse)
    - [MissingSecret](#paas-manifest-v1-MissingSecret)
    - [PlanEntry](#paas-manifest-v1-PlanEntry)
    - [PlanManifestRequest](#paas-manifest-v1-PlanManifestRequest)
    - [PlanManifestResponse](#paas-manifest-v1-PlanManifestResponse)
    - [PublishTemplateRequest](#paas-manifest-v1-PublishTemplateRequest)
    - [ResourceResult](#paas-manifest-v1-ResourceResult)
    - [Template](#paas-manifest-v1-Template)
    - [TemplateParameter](#paas-manifest-v1-TemplateParameter)
    - [TemplateSource](#paas-manifest-v1-TemplateSource)
    - [TemplateSource.ParametersEntry](#paas-manifest-v1-TemplateSource-ParametersEntry)
    - [TemplateVersion](#paas-manifest-v1-TemplateVersion)
    - [UnpublishTemplateRequest](#paas-manifest-v1-UnpublishTemplateRequest)
    - [UnpublishTemplateResponse](#paas-manifest-v1-UnpublishTemplateResponse)
  
    - [ApplyStatus](#paas-manifest-v1-ApplyStatus)
    - [ParameterType](#paas-manifest-v1-ParameterType)
    - [PlanAction](#paas-manifest-v1-PlanAction)
    - [TemplateScope](#paas-manifest-v1-TemplateScope)
  
    - [ManifestService](#paas-manifest-v1-ManifestService)
  
- [paas/metering/v1/metering.proto](#paas_metering_v1_metering-proto)
    - [GetOrganizationProjectUsageRequest](#paas-metering-v1-GetOrganizationProjectUsageRequest)
    - [GetProjectUsageRequest](#paas-metering-v1-GetProjectUsageRequest)
    - [GetProjectUsageResponse](#paas-metering-v1-GetProjectUsageResponse)
    - [ListMetersRequest](#paas-metering-v1-ListMetersRequest)
    - [ListMetersResponse](#paas-metering-v1-ListMetersResponse)
    - [Meter](#paas-metering-v1-Meter)
    - [UsagePoint](#paas-metering-v1-UsagePoint)
    - [UsageSeries](#paas-metering-v1-UsageSeries)
  
    - [Granularity](#paas-metering-v1-Granularity)
    - [GroupBy](#paas-metering-v1-GroupBy)
  
    - [MeteringService](#paas-metering-v1-MeteringService)
  
- [paas/metering/v1/usage_source.proto](#paas_metering_v1_usage_source-proto)
    - [ClusterRetention](#paas-metering-v1-ClusterRetention)
    - [GetIntervalUsageRequest](#paas-metering-v1-GetIntervalUsageRequest)
    - [GetIntervalUsageResponse](#paas-metering-v1-GetIntervalUsageResponse)
    - [GetSnapshotRequest](#paas-metering-v1-GetSnapshotRequest)
    - [GetSnapshotResponse](#paas-metering-v1-GetSnapshotResponse)
    - [IntervalValue](#paas-metering-v1-IntervalValue)
    - [ListSupportedMetersRequest](#paas-metering-v1-ListSupportedMetersRequest)
    - [ListSupportedMetersResponse](#paas-metering-v1-ListSupportedMetersResponse)
    - [PartialFailure](#paas-metering-v1-PartialFailure)
    - [SnapshotValue](#paas-metering-v1-SnapshotValue)
    - [SupportedMeter](#paas-metering-v1-SupportedMeter)
  
    - [MeterKind](#paas-metering-v1-MeterKind)
  
    - [UsageSourceService](#paas-metering-v1-UsageSourceService)
  
- [paas/notification/v1/notification_common.proto](#paas_notification_v1_notification_common-proto)
    - [Scope](#paas-notification-v1-Scope)
    - [Severity](#paas-notification-v1-Severity)
  
- [paas/notification/v1/notification_destination.proto](#paas_notification_v1_notification_destination-proto)
    - [CreateDestinationRequest](#paas-notification-v1-CreateDestinationRequest)
    - [CreateDestinationResponse](#paas-notification-v1-CreateDestinationResponse)
    - [DeleteDestinationRequest](#paas-notification-v1-DeleteDestinationRequest)
    - [DeleteDestinationResponse](#paas-notification-v1-DeleteDestinationResponse)
    - [Destination](#paas-notification-v1-Destination)
    - [GetDestinationRequest](#paas-notification-v1-GetDestinationRequest)
    - [GetDestinationResponse](#paas-notification-v1-GetDestinationResponse)
    - [ListDestinationsRequest](#paas-notification-v1-ListDestinationsRequest)
    - [ListDestinationsResponse](#paas-notification-v1-ListDestinationsResponse)
    - [TestDestinationRequest](#paas-notification-v1-TestDestinationRequest)
    - [TestDestinationResponse](#paas-notification-v1-TestDestinationResponse)
    - [UpdateDestinationRequest](#paas-notification-v1-UpdateDestinationRequest)
    - [UpdateDestinationResponse](#paas-notification-v1-UpdateDestinationResponse)
  
    - [DestinationChannel](#paas-notification-v1-DestinationChannel)
    - [DestinationScope](#paas-notification-v1-DestinationScope)
  
- [paas/notification/v1/notification.proto](#paas_notification_v1_notification-proto)
    - [GetUnreadCountRequest](#paas-notification-v1-GetUnreadCountRequest)
    - [GetUnreadCountResponse](#paas-notification-v1-GetUnreadCountResponse)
    - [ListNotificationsRequest](#paas-notification-v1-ListNotificationsRequest)
    - [ListNotificationsResponse](#paas-notification-v1-ListNotificationsResponse)
    - [MarkAllAsReadRequest](#paas-notification-v1-MarkAllAsReadRequest)
    - [MarkAllAsReadResponse](#paas-notification-v1-MarkAllAsReadResponse)
    - [MarkAsReadRequest](#paas-notification-v1-MarkAsReadRequest)
    - [MarkAsReadResponse](#paas-notification-v1-MarkAsReadResponse)
    - [Notification](#paas-notification-v1-Notification)
    - [WatchNotificationsRequest](#paas-notification-v1-WatchNotificationsRequest)
  
    - [NotificationService](#paas-notification-v1-NotificationService)
  
- [paas/notification/v1/notification_ingest.proto](#paas_notification_v1_notification_ingest-proto)
    - [EventResult](#paas-notification-v1-EventResult)
    - [NotificationEvent](#paas-notification-v1-NotificationEvent)
    - [PublishEventsRequest](#paas-notification-v1-PublishEventsRequest)
    - [PublishEventsResponse](#paas-notification-v1-PublishEventsResponse)
  
    - [EventStatus](#paas-notification-v1-EventStatus)
  
    - [NotificationIngestService](#paas-notification-v1-NotificationIngestService)
  
- [paas/organization/v1/organization.proto](#paas_organization_v1_organization-proto)
    - [AddMemberRequest](#paas-organization-v1-AddMemberRequest)
    - [CreateOrganizationRequest](#paas-organization-v1-CreateOrganizationRequest)
    - [GetOrganizationRequest](#paas-organization-v1-GetOrganizationRequest)
    - [ListMembersRequest](#paas-organization-v1-ListMembersRequest)
    - [ListMembersResponse](#paas-organization-v1-ListMembersResponse)
    - [ListOrganizationsRequest](#paas-organization-v1-ListOrganizationsRequest)
    - [ListOrganizationsResponse](#paas-organization-v1-ListOrganizationsResponse)
    - [Organization](#paas-organization-v1-Organization)
    - [OrganizationMember](#paas-organization-v1-OrganizationMember)
    - [RemoveMemberRequest](#paas-organization-v1-RemoveMemberRequest)
    - [RemoveMemberResponse](#paas-organization-v1-RemoveMemberResponse)
  
    - [OrganizationService](#paas-organization-v1-OrganizationService)
  
- [paas/project/v1/project.proto](#paas_project_v1_project-proto)
    - [AvailableService](#paas-project-v1-AvailableService)
    - [CloseTaskRequest](#paas-project-v1-CloseTaskRequest)
    - [CreateEnvironmentRequest](#paas-project-v1-CreateEnvironmentRequest)
    - [CreateEnvironmentRequest.LabelsEntry](#paas-project-v1-CreateEnvironmentRequest-LabelsEntry)
    - [CreateProjectRequest](#paas-project-v1-CreateProjectRequest)
    - [CreateTaskRequest](#paas-project-v1-CreateTaskRequest)
    - [DeleteEnvironmentRequest](#paas-project-v1-DeleteEnvironmentRequest)
    - [DeleteEnvironmentResponse](#paas-project-v1-DeleteEnvironmentResponse)
    - [DeleteProjectRequest](#paas-project-v1-DeleteProjectRequest)
    - [DeleteProjectResponse](#paas-project-v1-DeleteProjectResponse)
    - [DisableServiceRequest](#paas-project-v1-DisableServiceRequest)
    - [DisableServiceResponse](#paas-project-v1-DisableServiceResponse)
    - [EnableServiceRequest](#paas-project-v1-EnableServiceRequest)
    - [EnableServiceResponse](#paas-project-v1-EnableServiceResponse)
    - [EnabledService](#paas-project-v1-EnabledService)
    - [Environment](#paas-project-v1-Environment)
    - [Environment.LabelsEntry](#paas-project-v1-Environment-LabelsEntry)
    - [ExtendTaskRequest](#paas-project-v1-ExtendTaskRequest)
    - [GetEnvironmentRequest](#paas-project-v1-GetEnvironmentRequest)
    - [GetProjectRequest](#paas-project-v1-GetProjectRequest)
    - [GetTaskRequest](#paas-project-v1-GetTaskRequest)
    - [ListAvailableServicesRequest](#paas-project-v1-ListAvailableServicesRequest)
    - [ListAvailableServicesResponse](#paas-project-v1-ListAvailableServicesResponse)
    - [ListEnabledServicesRequest](#paas-project-v1-ListEnabledServicesRequest)
    - [ListEnabledServicesResponse](#paas-project-v1-ListEnabledServicesResponse)
    - [ListEnvironmentsRequest](#paas-project-v1-ListEnvironmentsRequest)
    - [ListEnvironmentsResponse](#paas-project-v1-ListEnvironmentsResponse)
    - [ListProjectsRequest](#paas-project-v1-ListProjectsRequest)
    - [ListProjectsResponse](#paas-project-v1-ListProjectsResponse)
    - [ListTasksRequest](#paas-project-v1-ListTasksRequest)
    - [ListTasksResponse](#paas-project-v1-ListTasksResponse)
    - [Project](#paas-project-v1-Project)
    - [Task](#paas-project-v1-Task)
    - [UndeleteProjectRequest](#paas-project-v1-UndeleteProjectRequest)
    - [UpdateEnvironmentRequest](#paas-project-v1-UpdateEnvironmentRequest)
    - [UpdateProjectRequest](#paas-project-v1-UpdateProjectRequest)
  
    - [ProjectState](#paas-project-v1-ProjectState)
  
    - [ProjectService](#paas-project-v1-ProjectService)
  
- [paas/pubsub/v1/pubsub.proto](#paas_pubsub_v1_pubsub-proto)
    - [CreateSubscriptionRequest](#paas-pubsub-v1-CreateSubscriptionRequest)
    - [CreateSubscriptionRequest.LabelsEntry](#paas-pubsub-v1-CreateSubscriptionRequest-LabelsEntry)
    - [CreateTopicRequest](#paas-pubsub-v1-CreateTopicRequest)
    - [CreateTopicRequest.LabelsEntry](#paas-pubsub-v1-CreateTopicRequest-LabelsEntry)
    - [DeleteSubscriptionRequest](#paas-pubsub-v1-DeleteSubscriptionRequest)
    - [DeleteSubscriptionResponse](#paas-pubsub-v1-DeleteSubscriptionResponse)
    - [DeleteTopicRequest](#paas-pubsub-v1-DeleteTopicRequest)
    - [DeleteTopicResponse](#paas-pubsub-v1-DeleteTopicResponse)
    - [GetLimitsRequest](#paas-pubsub-v1-GetLimitsRequest)
    - [GetLimitsResponse](#paas-pubsub-v1-GetLimitsResponse)
    - [GetSubscriptionRequest](#paas-pubsub-v1-GetSubscriptionRequest)
    - [GetTopicRequest](#paas-pubsub-v1-GetTopicRequest)
    - [GetUsageRequest](#paas-pubsub-v1-GetUsageRequest)
    - [GetUsageResponse](#paas-pubsub-v1-GetUsageResponse)
    - [IssueCredentialsRequest](#paas-pubsub-v1-IssueCredentialsRequest)
    - [IssueCredentialsResponse](#paas-pubsub-v1-IssueCredentialsResponse)
    - [ListSubscriptionsRequest](#paas-pubsub-v1-ListSubscriptionsRequest)
    - [ListSubscriptionsResponse](#paas-pubsub-v1-ListSubscriptionsResponse)
    - [ListTopicsRequest](#paas-pubsub-v1-ListTopicsRequest)
    - [ListTopicsResponse](#paas-pubsub-v1-ListTopicsResponse)
    - [PeekMessagesRequest](#paas-pubsub-v1-PeekMessagesRequest)
    - [PeekMessagesResponse](#paas-pubsub-v1-PeekMessagesResponse)
    - [PublishMessageRequest](#paas-pubsub-v1-PublishMessageRequest)
    - [PublishMessageRequest.HeadersEntry](#paas-pubsub-v1-PublishMessageRequest-HeadersEntry)
    - [PublishMessageResponse](#paas-pubsub-v1-PublishMessageResponse)
    - [RevokeCredentialsRequest](#paas-pubsub-v1-RevokeCredentialsRequest)
    - [RevokeCredentialsResponse](#paas-pubsub-v1-RevokeCredentialsResponse)
    - [Subscription](#paas-pubsub-v1-Subscription)
    - [Subscription.LabelsEntry](#paas-pubsub-v1-Subscription-LabelsEntry)
    - [Topic](#paas-pubsub-v1-Topic)
    - [Topic.LabelsEntry](#paas-pubsub-v1-Topic-LabelsEntry)
    - [TopicMessage](#paas-pubsub-v1-TopicMessage)
    - [TopicMessage.HeadersEntry](#paas-pubsub-v1-TopicMessage-HeadersEntry)
    - [UpdateSubscriptionRequest](#paas-pubsub-v1-UpdateSubscriptionRequest)
    - [UpdateTopicRequest](#paas-pubsub-v1-UpdateTopicRequest)
  
    - [CredentialRole](#paas-pubsub-v1-CredentialRole)
    - [StartFrom](#paas-pubsub-v1-StartFrom)
  
    - [PubSubService](#paas-pubsub-v1-PubSubService)
  
- [paas/registry/v1/registry.proto](#paas_registry_v1_registry-proto)
    - [DeleteRepositoryRequest](#paas-registry-v1-DeleteRepositoryRequest)
    - [DeleteRepositoryResponse](#paas-registry-v1-DeleteRepositoryResponse)
    - [DeleteTagRequest](#paas-registry-v1-DeleteTagRequest)
    - [DeleteTagResponse](#paas-registry-v1-DeleteTagResponse)
    - [ListRepositoriesRequest](#paas-registry-v1-ListRepositoriesRequest)
    - [ListRepositoriesResponse](#paas-registry-v1-ListRepositoriesResponse)
    - [ListTagsRequest](#paas-registry-v1-ListTagsRequest)
    - [ListTagsResponse](#paas-registry-v1-ListTagsResponse)
  
    - [RegistryService](#paas-registry-v1-RegistryService)
  
- [paas/release/v1/release.proto](#paas_release_v1_release-proto)
    - [CanaryStep](#paas-release-v1-CanaryStep)
    - [Container](#paas-release-v1-Container)
    - [CreateReleaseRequest](#paas-release-v1-CreateReleaseRequest)
    - [EnvVar](#paas-release-v1-EnvVar)
    - [GetReleaseRequest](#paas-release-v1-GetReleaseRequest)
    - [ListReleasesRequest](#paas-release-v1-ListReleasesRequest)
    - [ListReleasesResponse](#paas-release-v1-ListReleasesResponse)
    - [Probe](#paas-release-v1-Probe)
    - [PromoteReleaseRequest](#paas-release-v1-PromoteReleaseRequest)
    - [Release](#paas-release-v1-Release)
    - [ReleaseCondition](#paas-release-v1-ReleaseCondition)
    - [RollbackReleaseRequest](#paas-release-v1-RollbackReleaseRequest)
    - [RolloutAnalysis](#paas-release-v1-RolloutAnalysis)
    - [RolloutStrategy](#paas-release-v1-RolloutStrategy)
  
    - [ProbeType](#paas-release-v1-ProbeType)
    - [RolloutType](#paas-release-v1-RolloutType)
  
    - [ReleaseService](#paas-release-v1-ReleaseService)
  
- [paas/routing/v1/routing.proto](#paas_routing_v1_routing-proto)
    - [CreateCustomDomainRequest](#paas-routing-v1-CreateCustomDomainRequest)
    - [CreateCustomDomainRequest.LabelsEntry](#paas-routing-v1-CreateCustomDomainRequest-LabelsEntry)
    - [CustomDomain](#paas-routing-v1-CustomDomain)
    - [CustomDomain.LabelsEntry](#paas-routing-v1-CustomDomain-LabelsEntry)
    - [DeleteCustomDomainRequest](#paas-routing-v1-DeleteCustomDomainRequest)
    - [DeleteCustomDomainResponse](#paas-routing-v1-DeleteCustomDomainResponse)
    - [DnsRecord](#paas-routing-v1-DnsRecord)
    - [DomainCheck](#paas-routing-v1-DomainCheck)
    - [GetCustomDomainRequest](#paas-routing-v1-GetCustomDomainRequest)
    - [GetLimitsRequest](#paas-routing-v1-GetLimitsRequest)
    - [GetLimitsResponse](#paas-routing-v1-GetLimitsResponse)
    - [ListCustomDomainsRequest](#paas-routing-v1-ListCustomDomainsRequest)
    - [ListCustomDomainsResponse](#paas-routing-v1-ListCustomDomainsResponse)
    - [UpdateCustomDomainRequest](#paas-routing-v1-UpdateCustomDomainRequest)
    - [VerifyCustomDomainRequest](#paas-routing-v1-VerifyCustomDomainRequest)
  
    - [RoutingService](#paas-routing-v1-RoutingService)
  
- [paas/secret/v1/secret.proto](#paas_secret_v1_secret-proto)
    - [AccessSecretVersionRequest](#paas-secret-v1-AccessSecretVersionRequest)
    - [AccessSecretVersionResponse](#paas-secret-v1-AccessSecretVersionResponse)
    - [AddSecretVersionRequest](#paas-secret-v1-AddSecretVersionRequest)
    - [CreateSecretRequest](#paas-secret-v1-CreateSecretRequest)
    - [CreateSecretRequest.LabelsEntry](#paas-secret-v1-CreateSecretRequest-LabelsEntry)
    - [DeleteSecretRequest](#paas-secret-v1-DeleteSecretRequest)
    - [DeleteSecretResponse](#paas-secret-v1-DeleteSecretResponse)
    - [DestroySecretVersionRequest](#paas-secret-v1-DestroySecretVersionRequest)
    - [DisableSecretVersionRequest](#paas-secret-v1-DisableSecretVersionRequest)
    - [EnableSecretVersionRequest](#paas-secret-v1-EnableSecretVersionRequest)
    - [GetSecretRequest](#paas-secret-v1-GetSecretRequest)
    - [ListSecretVersionsRequest](#paas-secret-v1-ListSecretVersionsRequest)
    - [ListSecretVersionsResponse](#paas-secret-v1-ListSecretVersionsResponse)
    - [ListSecretsRequest](#paas-secret-v1-ListSecretsRequest)
    - [ListSecretsResponse](#paas-secret-v1-ListSecretsResponse)
    - [RestoreSecretRequest](#paas-secret-v1-RestoreSecretRequest)
    - [Secret](#paas-secret-v1-Secret)
    - [Secret.LabelsEntry](#paas-secret-v1-Secret-LabelsEntry)
    - [SecretVersion](#paas-secret-v1-SecretVersion)
    - [UpdateSecretRequest](#paas-secret-v1-UpdateSecretRequest)
  
    - [SecretVersionState](#paas-secret-v1-SecretVersionState)
  
    - [SecretService](#paas-secret-v1-SecretService)
  
- [paas/storage/v1/storage.proto](#paas_storage_v1_storage-proto)
    - [Bucket](#paas-storage-v1-Bucket)
    - [Bucket.LabelsEntry](#paas-storage-v1-Bucket-LabelsEntry)
    - [BucketCondition](#paas-storage-v1-BucketCondition)
    - [CreateBucketRequest](#paas-storage-v1-CreateBucketRequest)
    - [CreateBucketRequest.LabelsEntry](#paas-storage-v1-CreateBucketRequest-LabelsEntry)
    - [DeleteBucketRequest](#paas-storage-v1-DeleteBucketRequest)
    - [DeleteBucketResponse](#paas-storage-v1-DeleteBucketResponse)
    - [GetBucketRequest](#paas-storage-v1-GetBucketRequest)
    - [GetLimitsRequest](#paas-storage-v1-GetLimitsRequest)
    - [GetLimitsResponse](#paas-storage-v1-GetLimitsResponse)
    - [GetObjectRequest](#paas-storage-v1-GetObjectRequest)
    - [GetObjectResponse](#paas-storage-v1-GetObjectResponse)
    - [GetStorageCredentialsRequest](#paas-storage-v1-GetStorageCredentialsRequest)
    - [GetStorageCredentialsResponse](#paas-storage-v1-GetStorageCredentialsResponse)
    - [ListBucketsRequest](#paas-storage-v1-ListBucketsRequest)
    - [ListBucketsResponse](#paas-storage-v1-ListBucketsResponse)
    - [ListObjectsRequest](#paas-storage-v1-ListObjectsRequest)
    - [ListObjectsResponse](#paas-storage-v1-ListObjectsResponse)
    - [ObjectInfo](#paas-storage-v1-ObjectInfo)
    - [PutObjectRequest](#paas-storage-v1-PutObjectRequest)
    - [PutObjectResponse](#paas-storage-v1-PutObjectResponse)
    - [RestoreBucketRequest](#paas-storage-v1-RestoreBucketRequest)
    - [UpdateBucketRequest](#paas-storage-v1-UpdateBucketRequest)
  
    - [DataAccess](#paas-storage-v1-DataAccess)
  
    - [StorageService](#paas-storage-v1-StorageService)
  
- [paas/workloadobs/v1/workloadobs.proto](#paas_workloadobs_v1_workloadobs-proto)
    - [GetWorkloadLogsRequest](#paas-workloadobs-v1-GetWorkloadLogsRequest)
    - [GetWorkloadMetricsRequest](#paas-workloadobs-v1-GetWorkloadMetricsRequest)
    - [GetWorkloadMetricsResponse](#paas-workloadobs-v1-GetWorkloadMetricsResponse)
    - [LogEntry](#paas-workloadobs-v1-LogEntry)
    - [MetricPoint](#paas-workloadobs-v1-MetricPoint)
    - [QueryWorkloadLogsRequest](#paas-workloadobs-v1-QueryWorkloadLogsRequest)
    - [QueryWorkloadLogsResponse](#paas-workloadobs-v1-QueryWorkloadLogsResponse)
  
    - [LogLevel](#paas-workloadobs-v1-LogLevel)
    - [WorkloadKind](#paas-workloadobs-v1-WorkloadKind)
    - [WorkloadMetric](#paas-workloadobs-v1-WorkloadMetric)
  
    - [WorkloadObservabilityService](#paas-workloadobs-v1-WorkloadObservabilityService)
  
- [paas/workspace/v1/workspace.proto](#paas_workspace_v1_workspace-proto)
    - [CreateWorkspaceRequest](#paas-workspace-v1-CreateWorkspaceRequest)
    - [DeleteWorkspaceRequest](#paas-workspace-v1-DeleteWorkspaceRequest)
    - [DeleteWorkspaceResponse](#paas-workspace-v1-DeleteWorkspaceResponse)
    - [ExecCommandRequest](#paas-workspace-v1-ExecCommandRequest)
    - [ExecCommandResponse](#paas-workspace-v1-ExecCommandResponse)
    - [GetExecRequest](#paas-workspace-v1-GetExecRequest)
    - [GetExecResponse](#paas-workspace-v1-GetExecResponse)
    - [GetWorkspaceRequest](#paas-workspace-v1-GetWorkspaceRequest)
    - [ListWorkspaceImagesRequest](#paas-workspace-v1-ListWorkspaceImagesRequest)
    - [ListWorkspaceImagesResponse](#paas-workspace-v1-ListWorkspaceImagesResponse)
    - [ListWorkspacesRequest](#paas-workspace-v1-ListWorkspacesRequest)
    - [ListWorkspacesResponse](#paas-workspace-v1-ListWorkspacesResponse)
    - [ReadFileRequest](#paas-workspace-v1-ReadFileRequest)
    - [ReadFileResponse](#paas-workspace-v1-ReadFileResponse)
    - [StartExecRequest](#paas-workspace-v1-StartExecRequest)
    - [StartExecResponse](#paas-workspace-v1-StartExecResponse)
    - [Workspace](#paas-workspace-v1-Workspace)
    - [WorkspaceApplicationAccess](#paas-workspace-v1-WorkspaceApplicationAccess)
    - [WorkspaceVolume](#paas-workspace-v1-WorkspaceVolume)
    - [WriteFileRequest](#paas-workspace-v1-WriteFileRequest)
    - [WriteFileResponse](#paas-workspace-v1-WriteFileResponse)
  
    - [WorkspaceNetwork](#paas-workspace-v1-WorkspaceNetwork)
    - [WorkspacePlan](#paas-workspace-v1-WorkspacePlan)
  
    - [WorkspaceService](#paas-workspace-v1-WorkspaceService)
  
- [Scalar Value Types](#scalar-value-types)



<a name="paas_api_v1_options-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/api/v1/options.proto


 

 


<a name="paas_api_v1_options-proto-extensions"></a>

### File-level Extensions
| Extension | Type | Base | Number | Description |
| --------- | ---- | ---- | ------ | ----------- |
| immutable | bool | .google.protobuf.FieldOptions | 50103 |  |
| input_only | bool | .google.protobuf.FieldOptions | 50104 | Applied to write-only values (API keys, client secrets and so on). Place them in the request&#39;s `resource`; they can be updated with update_mask. The server never includes this value in any response (whether it is set is expressed by a separate field). |

 

 



<a name="paas_common_v1_status-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/common/v1/status.proto



<a name="paas-common-v1-ResourceStatus"></a>

### ResourceStatus
ResourceStatus is the one contract clients read to decide whether a resource
is done, failed, or still moving. Settled phases are AVAILABLE, FAILED,
STOPPED and DELETED; IN_PROGRESS and DELETING are in flight.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| phase | [ResourcePhase](#paas-common-v1-ResourcePhase) |  |  |
| reason | [string](#string) |  | Machine-readable PascalCase cause, e.g. ProgressDeadlineExceeded. Always set when phase is IN_PROGRESS, FAILED or STOPPED. |
| message | [string](#string) |  | Human-readable detail for the reason; may be empty. |





 


<a name="paas-common-v1-ResourcePhase"></a>

### ResourcePhase
ResourcePhase is the coarse state every resource reports (ADR-0136).
Finer distinctions (AwaitingPromotion, Superseded, Suspended, ...) go in
ResourceStatus.reason, never in new enum values.

| Name | Number | Description |
| ---- | ------ | ----------- |
| RESOURCE_PHASE_UNSPECIFIED | 0 |  |
| RESOURCE_PHASE_IN_PROGRESS | 1 | Preparing, running, or waiting (including for a person: see reason). |
| RESOURCE_PHASE_AVAILABLE | 2 | Usable, or finished successfully. |
| RESOURCE_PHASE_FAILED | 3 |  |
| RESOURCE_PHASE_STOPPED | 4 | Deliberately not running, retired, or nothing deployed yet (Suspended, Superseded, Skipped, NoActiveRelease, NoActiveVersion). |
| RESOURCE_PHASE_DELETING | 5 |  |
| RESOURCE_PHASE_DELETED | 6 |  |


 

 

 



<a name="paas_mcp_v1_annotations-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/mcp/v1/annotations.proto



<a name="paas-mcp-v1-FieldOptions"></a>

### FieldOptions



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| description | [string](#string) |  | Description of this field on its own. Write information that the field name alone does not convey: what value it represents, the behavior when omitted, units, format and so on. |
| required | [bool](#bool) |  | If true, this field is included in required of inputSchema. Apply it to values that the server rejects when left empty (such as the id that determines the target). The confirm_field of a destructive tool is always required even without it. |
| hidden | [bool](#bool) |  | If true, this field cannot be specified through MCP. It does not appear in inputSchema, and a call that specifies it is rejected before the RPC runs. Apply it to settings that must not be left to the LLM. |






<a name="paas-mcp-v1-ToolOptions"></a>

### ToolOptions



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| destructive | [bool](#bool) |  | If true, user confirmation through MCP elicitation is required before execution (ADR-0033 Decision 3, services/mcp-adapter/confirm.go). |
| confirm_field | [string](#string) |  | When destructive=true, the name of the request field to be re-entered for confirmation. |
| exclude | [bool](#bool) |  | If true, this RPC is not exposed as an MCP tool. An escape hatch for RPCs that need their own confirmation UX or output formatting (hand-written in services/mcp-adapter/&lt;domain&gt;/tools.go, ADR-0035 Decision 3). |
| name_override | [string](#string) |  | If omitted, &#34;&lt;short service name&gt;_&lt;method in snake_case&gt;&#34; is derived mechanically (ADR-0035 Decision 2). |
| description | [string](#string) |  | Description presented to the LLM as the MCP tool. Describe in at least 3-4 sentences what the RPC does, when to use it and what it does not return (RegisterAll/ResolveTools return an error for an empty string; this removes the earlier implementation that used the raw RPC name as the Description, prompt-audit 2026-09-24). |
| operator_only | [bool](#bool) |  | If true, this RPC is registered only on the Operator-facing MCP listener (protomcp.AudienceOperator) and excluded from the Tenant-facing MCP listener (protomcp.AudienceTenant) (ADR-0036). When giving (paas.mcp.v1.tool) to an RPC under IamPlatformAdminService (ADR-0022; it has no CheckPermission and is protected only by the network boundary), set this to true by default. |
| recoverable | [bool](#bool) |  | If true, the result of this destructive RPC can be undone later (for example, a deletion request with a grace period). The confirmation message says that it can be restored instead of that it cannot be undone. Meaningful only when destructive=true. |
| requires_write | [bool](#bool) |  | If true, calling it requires the MCP change scope (mcp:write) even if its name is a read (Get/List/Query/Peek). Apply it to RPCs whose response contains credentials usable for writing (update of ADR-0034, pkg/mcpaccess). |
| call_timeout_seconds | [int32](#int32) |  | Deadline (seconds) given to the upstream RPC. 0 means the default of the adapter&#39;s connection (30 seconds). Apply it to RPCs whose processing time limit is longer. |





 

 


<a name="paas_mcp_v1_annotations-proto-extensions"></a>

### File-level Extensions
| Extension | Type | Base | Number | Description |
| --------- | ---- | ---- | ------ | ----------- |
| field | FieldOptions | .google.protobuf.FieldOptions | 50102 |  |
| tool | ToolOptions | .google.protobuf.MethodOptions | 50101 |  |

 

 



<a name="paas_ai_v1_ai-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/ai/v1/ai.proto



<a name="paas-ai-v1-AiCredential"></a>

### AiCredential
One row of ai_credentials. It does not include the API key.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| ai_credential_id | [string](#string) |  |  |
| scope | [AiCredentialScope](#paas-ai-v1-AiCredentialScope) |  |  |
| scope_id | [string](#string) |  | Empty for OPERATOR. Otherwise the Organization / Project ID. |
| provider | [AiProvider](#paas-ai-v1-AiProvider) |  |  |
| base_url | [string](#string) |  | Set only for openai_compatible. |
| api_key_set | [bool](#bool) |  | For showing whether a key is set. It returns no part of the key, not even the last 4 characters. |
| fast_model | [string](#string) |  | Model names for the two tiers that features choose between. |
| smart_model | [string](#string) |  |  |
| enabled | [bool](#bool) |  |  |
| last_verify_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Time of the last successful connectivity check. Unset if never verified. |
| last_error | [string](#string) |  | Reason the most recent connectivity check failed. Does not include the key value. Empty on success. |
| created_by | [string](#string) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| update_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| warnings | [string](#string) | repeated | Warnings at registration (for example, the model does not support tool use). The credential can still be saved. |
| api_key | [string](#string) |  | Used only as input to the update request. Not included in responses (api_key_set tells whether it is set). |
| etag | [string](#string) |  | Opaque string. Required in resource.etag of UpdateAiCredential, which fails with ABORTED if a changeable field has changed since it was read. |






<a name="paas-ai-v1-AiRun"></a>

### AiRun
AiRun is one started analysis or design.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| ai_run_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| feature | [string](#string) |  |  |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  |  |
| analysis | [AnalyzeFailureResult](#paas-ai-v1-AnalyzeFailureResult) |  |  |
| design | [DesignArchitectureResult](#paas-ai-v1-DesignArchitectureResult) |  |  |






<a name="paas-ai-v1-AiUsageDay"></a>

### AiUsageDay
Usage of one feature on one day.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| day_start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | 00:00 UTC of that day. |
| feature | [string](#string) |  |  |
| input_tokens | [int64](#int64) |  |  |
| output_tokens | [int64](#int64) |  |  |
| requests | [int64](#int64) |  |  |






<a name="paas-ai-v1-AnalyzeFailureEvidence"></a>

### AnalyzeFailureEvidence
Evidence. source is the resource or tool referred to (for example &#34;build_get_build_logs&#34;), and
excerpt is the one to few lines of original text actually seen there.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| source | [string](#string) |  |  |
| excerpt | [string](#string) |  |  |






<a name="paas-ai-v1-AnalyzeFailureRequest"></a>

### AnalyzeFailureRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| build_id | [string](#string) |  |  |
| release_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |






<a name="paas-ai-v1-AnalyzeFailureResult"></a>

### AnalyzeFailureResult



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| summary | [string](#string) |  |  |
| probable_cause | [string](#string) |  | Explanation of the cause, which includes inference. Facts are shown in evidence. |
| evidence | [AnalyzeFailureEvidence](#paas-ai-v1-AnalyzeFailureEvidence) | repeated |  |
| suggestions | [string](#string) | repeated |  |






<a name="paas-ai-v1-ChatDone"></a>

### ChatDone



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| text | [string](#string) |  |  |
| input_tokens | [int64](#int64) |  |  |
| output_tokens | [int64](#int64) |  |  |






<a name="paas-ai-v1-ChatEvent"></a>

### ChatEvent
Progress and the final answer. Tool arguments and outputs are not included (only the name and whether it succeeded).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| text | [string](#string) |  | Intermediate text from the model attached to a tool call. |
| tool_call | [ChatToolCall](#paas-ai-v1-ChatToolCall) |  |  |
| tool_result | [ChatToolResult](#paas-ai-v1-ChatToolResult) |  |  |
| done | [ChatDone](#paas-ai-v1-ChatDone) |  | The last message, sent once. |






<a name="paas-ai-v1-ChatMessage"></a>

### ChatMessage



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| role | [ChatRole](#paas-ai-v1-ChatRole) |  |  |
| text | [string](#string) |  |  |






<a name="paas-ai-v1-ChatRequest"></a>

### ChatRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| messages | [ChatMessage](#paas-ai-v1-ChatMessage) | repeated | Conversation history (oldest first). The last entry must be USER. |






<a name="paas-ai-v1-ChatToolCall"></a>

### ChatToolCall



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| tool | [string](#string) |  |  |






<a name="paas-ai-v1-ChatToolResult"></a>

### ChatToolResult



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| tool | [string](#string) |  |  |
| is_error | [bool](#bool) |  |  |






<a name="paas-ai-v1-CreateAiCredentialRequest"></a>

### CreateAiCredentialRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| scope | [AiCredentialScope](#paas-ai-v1-AiCredentialScope) |  | ORGANIZATION or PROJECT. OPERATOR is created through AiOperatorService. |
| scope_id | [string](#string) |  |  |
| provider | [AiProvider](#paas-ai-v1-AiProvider) |  |  |
| base_url | [string](#string) |  |  |
| api_key | [string](#string) |  |  |
| fast_model | [string](#string) |  |  |
| smart_model | [string](#string) |  |  |






<a name="paas-ai-v1-DeleteAiCredentialRequest"></a>

### DeleteAiCredentialRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| ai_credential_id | [string](#string) |  |  |






<a name="paas-ai-v1-DeleteAiCredentialResponse"></a>

### DeleteAiCredentialResponse







<a name="paas-ai-v1-DesignArchitectureRequest"></a>

### DesignArchitectureRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  | Optional. If empty, the design chooses either a new one or an existing one. |
| requirements | [string](#string) |  | Requirements in natural language. Up to 16 KiB. Strings that look like values are masked before being sent to the LLM. |






<a name="paas-ai-v1-DesignArchitectureResult"></a>

### DesignArchitectureResult



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| summary | [string](#string) |  |  |
| design_notes | [string](#string) | repeated | Rationale for the design, and how to fill in values (such as secrets). |
| manifest_yaml | [string](#string) |  | Format of sdk/go/manifest. It can be passed to minerva apply -f as is. |
| plan | [DesignPlanEntry](#paas-ai-v1-DesignPlanEntry) | repeated | Computed by the server re-validating the final manifest. Empty if not valid. |
| unsupported | [string](#string) | repeated | Requirements that cannot be declared in a manifest. They are not silently replaced with another configuration. |
| assumptions | [string](#string) | repeated | Values the model filled in that were not in the requirements. The user should check them. |
| valid | [bool](#bool) |  | Whether the final manifest passed validation. |
| errors | [string](#string) | repeated | Validation errors when valid is false (as is). |






<a name="paas-ai-v1-DesignPlanEntry"></a>

### DesignPlanEntry
One line of the plan: what happens to one manifest resource when applied.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| kind | [string](#string) |  |  |
| name | [string](#string) |  |  |
| action | [string](#string) |  | create / update / replace / noop |






<a name="paas-ai-v1-GetAiCredentialRequest"></a>

### GetAiCredentialRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| ai_credential_id | [string](#string) |  |  |






<a name="paas-ai-v1-GetAiRunRequest"></a>

### GetAiRunRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| ai_run_id | [string](#string) |  |  |






<a name="paas-ai-v1-GetAiUsageRequest"></a>

### GetAiUsageRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| days | [int32](#int32) |  | Number of most recent days, including today (UTC). 0 means 30; the maximum is 90. |






<a name="paas-ai-v1-GetAiUsageResponse"></a>

### GetAiUsageResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| days | [AiUsageDay](#paas-ai-v1-AiUsageDay) | repeated | Ascending by date, and by feature name within a day. Days without usage are not included. |






<a name="paas-ai-v1-GetEffectiveAiCredentialRequest"></a>

### GetEffectiveAiCredentialRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-ai-v1-GetEffectiveAiCredentialResponse"></a>

### GetEffectiveAiCredentialResponse
Result of the resolution (ai-service-design.md chapter 4). available=false if there is no enabled credential.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| available | [bool](#bool) |  |  |
| source_scope | [AiCredentialScope](#paas-ai-v1-AiCredentialScope) |  | Set only when available. |
| provider | [AiProvider](#paas-ai-v1-AiProvider) |  |  |
| fast_model | [string](#string) |  |  |
| smart_model | [string](#string) |  |  |






<a name="paas-ai-v1-ListAiCredentialsRequest"></a>

### ListAiCredentialsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| scope | [AiCredentialScope](#paas-ai-v1-AiCredentialScope) |  | ORGANIZATION or PROJECT. There is one row per scope, so the result has 0 or 1 entries. |
| scope_id | [string](#string) |  |  |






<a name="paas-ai-v1-ListAiCredentialsResponse"></a>

### ListAiCredentialsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| credentials | [AiCredential](#paas-ai-v1-AiCredential) | repeated |  |






<a name="paas-ai-v1-SetAiCredentialEnabledRequest"></a>

### SetAiCredentialEnabledRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| ai_credential_id | [string](#string) |  |  |
| enabled | [bool](#bool) |  |  |






<a name="paas-ai-v1-UpdateAiCredentialRequest"></a>

### UpdateAiCredentialRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| ai_credential_id | [string](#string) |  |  |
| resource | [AiCredential](#paas-ai-v1-AiCredential) |  | New values for the fields listed in update_mask. The changeable fields are base_url, api_key, fast_model and smart_model. Fields not listed keep their current values. When changing base_url, list api_key in the same mask (so that a stored key is not sent to a new destination). |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |






<a name="paas-ai-v1-VerifyAiCredentialRequest"></a>

### VerifyAiCredentialRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| ai_credential_id | [string](#string) |  |  |





 


<a name="paas-ai-v1-AiCredentialScope"></a>

### AiCredentialScope


| Name | Number | Description |
| ---- | ------ | ----------- |
| AI_CREDENTIAL_SCOPE_UNSPECIFIED | 0 |  |
| AI_CREDENTIAL_SCOPE_OPERATOR | 1 |  |
| AI_CREDENTIAL_SCOPE_ORGANIZATION | 2 |  |
| AI_CREDENTIAL_SCOPE_PROJECT | 3 |  |



<a name="paas-ai-v1-AiProvider"></a>

### AiProvider


| Name | Number | Description |
| ---- | ------ | ----------- |
| AI_PROVIDER_UNSPECIFIED | 0 |  |
| AI_PROVIDER_ANTHROPIC | 1 |  |
| AI_PROVIDER_OPENAI_COMPATIBLE | 2 | Chat Completions compatible endpoint. base_url is required. |



<a name="paas-ai-v1-ChatRole"></a>

### ChatRole


| Name | Number | Description |
| ---- | ------ | ----------- |
| CHAT_ROLE_UNSPECIFIED | 0 |  |
| CHAT_ROLE_USER | 1 |  |
| CHAT_ROLE_ASSISTANT | 2 |  |


 

 


<a name="paas-ai-v1-AiService"></a>

### AiService
ai-service-design.md chapters 3 and 5. AiService for tenants. It manages LLM
credentials (BYOK) in PROJECT / ORGANIZATION scope and resolves which
credential a project uses. OPERATOR scope belongs to AiOperatorService (ai_operator.proto).

No RPC includes the API key in its response (only a mask and the state). Managing
credentials is limited to human operation and is not exposed as MCP tools (no mcp
annotation, ai-service-design.md chapter 10). The only ones exposed are the read-only
GetEffectiveAiCredential and AnalyzeFailure, which investigates with read-only tools.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateAiCredential | [CreateAiCredentialRequest](#paas-ai-v1-CreateAiCredentialRequest) | [AiCredential](#paas-ai-v1-AiCredential) | Runs a connectivity check on creation, and does not save the credential if it fails. |
| UpdateAiCredential | [UpdateAiCredentialRequest](#paas-ai-v1-UpdateAiCredentialRequest) | [AiCredential](#paas-ai-v1-AiCredential) | If api_key is empty, the existing key is kept. When the key or a model changes, a connectivity check runs, and nothing is saved if it fails. Changing base_url also requires api_key (so that a stored key is not sent to a different endpoint). resource.etag is required: INVALID_ARGUMENT if missing, ABORTED if stale. |
| DeleteAiCredential | [DeleteAiCredentialRequest](#paas-ai-v1-DeleteAiCredentialRequest) | [DeleteAiCredentialResponse](#paas-ai-v1-DeleteAiCredentialResponse) |  |
| SetAiCredentialEnabled | [SetAiCredentialEnabledRequest](#paas-ai-v1-SetAiCredentialEnabledRequest) | [AiCredential](#paas-ai-v1-AiCredential) | Stops / resumes a credential without deleting it. |
| GetAiCredential | [GetAiCredentialRequest](#paas-ai-v1-GetAiCredentialRequest) | [AiCredential](#paas-ai-v1-AiCredential) |  |
| ListAiCredentials | [ListAiCredentialsRequest](#paas-ai-v1-ListAiCredentialsRequest) | [ListAiCredentialsResponse](#paas-ai-v1-ListAiCredentialsResponse) |  |
| VerifyAiCredential | [VerifyAiCredentialRequest](#paas-ai-v1-VerifyAiCredentialRequest) | [AiCredential](#paas-ai-v1-AiCredential) | Runs the connectivity check again with the stored credential and updates last_verify_time / last_error. |
| GetEffectiveAiCredential | [GetEffectiveAiCredentialRequest](#paas-ai-v1-GetEffectiveAiCredentialRequest) | [GetEffectiveAiCredentialResponse](#paas-ai-v1-GetEffectiveAiCredentialResponse) | Returns where the credential used by the project comes from. The UI uses it to decide whether to show the feature. |
| GetAiUsage | [GetAiUsageRequest](#paas-ai-v1-GetAiUsageRequest) | [GetAiUsageResponse](#paas-ai-v1-GetAiUsageResponse) | Returns the project&#39;s token usage by UTC day and feature (for visualization, not billing). Requires ai.usage.read (tier=reader). It counts only what was recorded in that project, regardless of where the credential came from (PROJECT / ORGANIZATION). |
| AnalyzeFailure | [AnalyzeFailureRequest](#paas-ai-v1-AnalyzeFailureRequest) | [AiRun](#paas-ai-v1-AiRun) | Investigates the cause of a deployment failure (Build / Release / Application) using only read-only tools and returns a structured result. Requires ai.use (tier=writer). It calls each service with the caller&#39;s token, so the result is limited to what the caller can read. Fails with FAILED_PRECONDITION if there is no enabled credential. |
| Chat | [ChatRequest](#paas-ai-v1-ChatRequest) | [ChatEvent](#paas-ai-v1-ChatEvent) stream | Answers a question about the project by investigating with read-only tools only. No history is stored: the caller passes the conversation history in messages every time, and the server remembers nothing. The response is a stream of progress (tool calls) and the final answer. Requires ai.use (tier=writer), and calls each service with the caller&#39;s token. Fails with FAILED_PRECONDITION if there is no enabled credential. Not exposed as an MCP tool because it is a stream. |
| DesignArchitecture | [DesignArchitectureRequest](#paas-ai-v1-DesignArchitectureRequest) | [AiRun](#paas-ai-v1-AiRun) | Starts a run that builds a proposed configuration and manifest (sdk/go/manifest, ADR-0130) from requirements in natural language. It does not apply anything: the user applies the manifest_yaml output with `minerva apply -f`. Requires ai.use (tier=writer), and reads each service with the caller&#39;s token. plan and valid are not the model&#39;s own claim but the result of the server re-validating after the loop. Fails with FAILED_PRECONDITION if there is no enabled credential. |
| GetAiRun | [GetAiRunRequest](#paas-ai-v1-GetAiRunRequest) | [AiRun](#paas-ai-v1-AiRun) | Returns the state and result of a started run. Only the caller who started it can read it. The result is kept only for a short time, and status remains after the result is gone (ADR-0159). |

 



<a name="paas_application_v1_volume-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/application/v1/volume.proto



<a name="paas-application-v1-CreateVolumeRequest"></a>

### CreateVolumeRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| display_name | [string](#string) |  |  |
| size_gb | [int32](#int32) |  |  |
| deletion_protection | [bool](#bool) | optional | Unset means protected, so the data is not lost by an accidental delete. |
| access_mode | [VolumeAccessMode](#paas-application-v1-VolumeAccessMode) |  |  |
| task_id | [string](#string) |  |  |






<a name="paas-application-v1-DeleteVolumeRequest"></a>

### DeleteVolumeRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| volume_id | [string](#string) |  |  |






<a name="paas-application-v1-DeleteVolumeResponse"></a>

### DeleteVolumeResponse







<a name="paas-application-v1-GetVolumeRequest"></a>

### GetVolumeRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| volume_id | [string](#string) |  |  |






<a name="paas-application-v1-ListVolumesRequest"></a>

### ListVolumesRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |
| name | [string](#string) |  |  |






<a name="paas-application-v1-ListVolumesResponse"></a>

### ListVolumesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| volumes | [Volume](#paas-application-v1-Volume) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-application-v1-UpdateVolumeRequest"></a>

### UpdateVolumeRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| volume_id | [string](#string) |  |  |
| resource | [Volume](#paas-application-v1-Volume) |  |  |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |






<a name="paas-application-v1-Volume"></a>

### Volume



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| volume_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| name | [string](#string) |  | Name unique within the Environment (DNS-1035 label, up to 40 characters). It cannot be changed after creation. |
| display_name | [string](#string) |  |  |
| size_gb | [int32](#int32) |  | GiB. It can only be increased. |
| deletion_protection | [bool](#bool) |  |  |
| capacity_gb | [int32](#int32) |  | Capacity the PVC has actually reached. Smaller than size_gb while expanding. |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | Derived from the Volume&#39;s conditions. PENDING/WaitingForFirstConsumer is normal until a Pod uses it. |
| used_by | [string](#string) | repeated | IDs of the Applications and Jobs that mount this Volume. |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| etag | [string](#string) |  | Opaque version. Required by UpdateVolume. |
| access_mode | [VolumeAccessMode](#paas-application-v1-VolumeAccessMode) |  | Cannot be changed after creation. |
| task_id | [string](#string) |  | The Task that owns the Volume (ADR-0157, ADR-0176): it is deleted when the Task expires or is closed. Empty for a Volume no Task owns. Output only. |






<a name="paas-application-v1-VolumeMount"></a>

### VolumeMount
VolumeMount mounts one Volume of the same Environment into the container of an Application or Job.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| volume_id | [string](#string) |  |  |
| mount_path | [string](#string) |  |  |





 


<a name="paas-application-v1-VolumeAccessMode"></a>

### VolumeAccessMode
VolumeAccessMode is how many mounts may write at once (ADR-0176).

| Name | Number | Description |
| ---- | ------ | ----------- |
| VOLUME_ACCESS_MODE_UNSPECIFIED | 0 |  |
| VOLUME_ACCESS_MODE_READ_WRITE_ONCE | 1 | Written by one Application, or by Jobs that do not overlap. |
| VOLUME_ACCESS_MODE_READ_WRITE_MANY | 2 | Written by multiple Workspaces and one Application at the same time. Can be created only when the platform has RWX enabled. |


 

 


<a name="paas-application-v1-VolumeService"></a>

### VolumeService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateVolume | [CreateVolumeRequest](#paas-application-v1-CreateVolumeRequest) | [Volume](#paas-application-v1-Volume) |  |
| GetVolume | [GetVolumeRequest](#paas-application-v1-GetVolumeRequest) | [Volume](#paas-application-v1-Volume) |  |
| ListVolumes | [ListVolumesRequest](#paas-application-v1-ListVolumesRequest) | [ListVolumesResponse](#paas-application-v1-ListVolumesResponse) |  |
| UpdateVolume | [UpdateVolumeRequest](#paas-application-v1-UpdateVolumeRequest) | [Volume](#paas-application-v1-Volume) |  |
| DeleteVolume | [DeleteVolumeRequest](#paas-application-v1-DeleteVolumeRequest) | [DeleteVolumeResponse](#paas-application-v1-DeleteVolumeResponse) |  |

 



<a name="paas_application_v1_application-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/application/v1/application.proto



<a name="paas-application-v1-Application"></a>

### Application



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| application_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| display_name | [string](#string) |  |  |
| scaling | [ScalingPolicy](#paas-application-v1-ScalingPolicy) |  |  |
| resources | [ResourceRequirements](#paas-application-v1-ResourceRequirements) |  |  |
| active_release_ref | [string](#string) |  | Empty means not deployed. Promote / Rollback are expressed only by rewriting this. |
| current_release_ref | [string](#string) |  | The Release the Orchestrator has actually applied. It can temporarily differ from active_release_ref. |
| ready_replicas | [int32](#int32) |  |  |
| conditions | [ApplicationCondition](#paas-application-v1-ApplicationCondition) | repeated |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| suspended | [bool](#bool) |  | While true, the application is suspended (ADR-0086). No Pods run, but switching active_release_ref is still accepted. |
| name | [string](#string) |  | Name unique within the Environment (DNS-1035 label, up to 40 characters). It shares the namespace with Functions (ADR-0130). For web, it is the basis of the default host name (ADR-0080). It cannot be changed after creation. |
| hostname | [string](#string) |  | Default host name (`&lt;label&gt;.&lt;apps-domain&gt;`). This is the value the Orchestrator recorded in status; it is empty if not applied yet or if it lost a host name collision. |
| kind | [ApplicationKind](#paas-application-v1-ApplicationKind) |  | web or worker (ADR-0085). It cannot be changed after creation. A worker has no hostname. |
| auto_build | [AutoBuildSettings](#paas-application-v1-AutoBuildSettings) |  | If unset, automatic Build on Git push is disabled (ADR-0084). |
| access_auth | [ApplicationAuth](#paas-application-v1-ApplicationAuth) |  | Authentication mode of the public endpoint (ADR-0122). IAM requires a Bearer token and application.invoke. UNSPECIFIED for a worker, which is not published. |
| etag | [string](#string) |  | Opaque version. When passed to UpdateApplication, it fails with ABORTED if the resource changed since it was read. Required by UpdateApplication (ADR-0130). |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | Derived from conditions: STOPPED/Suspended, FAILED when Degraded, STOPPED/NoActiveRelease before the first Release, AVAILABLE when Ready (ADR-0136). |
| labels | [Application.LabelsEntry](#paas-application-v1-Application-LabelsEntry) | repeated | ADR-0130 Decision 16. Holds only the reserved key paas.dev/managed-by. |
| volumes | [VolumeMount](#paas-application-v1-VolumeMount) | repeated | ADR-0176. Volumes to mount. Canary cannot be used if there is even one. With a READ_WRITE_ONCE Volume, replicas are fixed to 1 (ADR-0191). |






<a name="paas-application-v1-Application-LabelsEntry"></a>

### Application.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-application-v1-ApplicationCondition"></a>

### ApplicationCondition



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| type | [string](#string) |  |  |
| status | [string](#string) |  |  |
| reason | [string](#string) |  |  |
| message | [string](#string) |  |  |






<a name="paas-application-v1-AutoBuildSettings"></a>

### AutoBuildSettings
AutoBuildSettings turns pushes to a Git branch into Builds (ADR-0084). A successful
push Build is then released automatically when the Application already has a Release.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| enabled | [bool](#bool) |  |  |
| url | [string](#string) |  |  |
| builder | [string](#string) |  |  |
| branch | [string](#string) |  |  |
| credential_ref | [string](#string) |  |  |
| context_dir | [string](#string) |  |  |
| dockerfile_path | [string](#string) |  |  |






<a name="paas-application-v1-CreateApplicationRequest"></a>

### CreateApplicationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| display_name | [string](#string) |  |  |
| scaling | [ScalingPolicy](#paas-application-v1-ScalingPolicy) |  |  |
| resources | [ResourceRequirements](#paas-application-v1-ResourceRequirements) |  |  |
| name | [string](#string) |  |  |
| kind | [ApplicationKind](#paas-application-v1-ApplicationKind) |  |  |
| access_auth | [ApplicationAuth](#paas-application-v1-ApplicationAuth) |  |  |
| request_id | [string](#string) |  |  |
| labels | [CreateApplicationRequest.LabelsEntry](#paas-application-v1-CreateApplicationRequest-LabelsEntry) | repeated |  |
| volumes | [VolumeMount](#paas-application-v1-VolumeMount) | repeated |  |






<a name="paas-application-v1-CreateApplicationRequest-LabelsEntry"></a>

### CreateApplicationRequest.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-application-v1-DeleteApplicationRequest"></a>

### DeleteApplicationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |






<a name="paas-application-v1-DeleteApplicationResponse"></a>

### DeleteApplicationResponse







<a name="paas-application-v1-GetApplicationRequest"></a>

### GetApplicationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |






<a name="paas-application-v1-GetAutoActivateRequest"></a>

### GetAutoActivateRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |






<a name="paas-application-v1-GetAutoActivateResponse"></a>

### GetAutoActivateResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| auto_activate | [bool](#bool) |  | True when a Release created by a successful Git-push Build becomes the active Release by itself. |






<a name="paas-application-v1-ListApplicationsRequest"></a>

### ListApplicationsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |
| name | [string](#string) |  |  |






<a name="paas-application-v1-ListApplicationsResponse"></a>

### ListApplicationsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| applications | [Application](#paas-application-v1-Application) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-application-v1-ResourceQuantities"></a>

### ResourceQuantities
ResourceQuantities are Kubernetes quantity strings (e.g. &#34;500m&#34;, &#34;256Mi&#34;).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| cpu | [string](#string) |  |  |
| memory | [string](#string) |  |  |






<a name="paas-application-v1-ResourceRequirements"></a>

### ResourceRequirements



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| requests | [ResourceQuantities](#paas-application-v1-ResourceQuantities) |  |  |
| limits | [ResourceQuantities](#paas-application-v1-ResourceQuantities) |  |  |






<a name="paas-application-v1-ResumeApplicationRequest"></a>

### ResumeApplicationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |






<a name="paas-application-v1-RotateWebhookSecretRequest"></a>

### RotateWebhookSecretRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |






<a name="paas-application-v1-RotateWebhookSecretResponse"></a>

### RotateWebhookSecretResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| secret | [string](#string) |  | The new secret. It cannot be read again. |
| webhook_path | [string](#string) |  | Path to register as the webhook URL on the platform&#39;s public API host. |






<a name="paas-application-v1-ScalingPolicy"></a>

### ScalingPolicy



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| min_replicas | [int32](#int32) |  |  |
| max_replicas | [int32](#int32) |  |  |
| metric | [ScalingMetric](#paas-application-v1-ScalingMetric) |  |  |
| target_utilization | [int32](#int32) |  |  |






<a name="paas-application-v1-SetAutoActivateRequest"></a>

### SetAutoActivateRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| auto_activate | [bool](#bool) |  |  |






<a name="paas-application-v1-SetAutoActivateResponse"></a>

### SetAutoActivateResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| auto_activate | [bool](#bool) |  | The stored value after the call. |






<a name="paas-application-v1-SuspendApplicationRequest"></a>

### SuspendApplicationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |






<a name="paas-application-v1-UpdateApplicationRequest"></a>

### UpdateApplicationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |
| resource | [Application](#paas-application-v1-Application) |  |  |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |





 


<a name="paas-application-v1-ApplicationAuth"></a>

### ApplicationAuth
ApplicationAuth is who may call the public endpoint of a WEB Application (ADR-0122).
Unspecified means IAM.

| Name | Number | Description |
| ---- | ------ | ----------- |
| APPLICATION_AUTH_UNSPECIFIED | 0 |  |
| APPLICATION_AUTH_IAM | 1 |  |
| APPLICATION_AUTH_PUBLIC | 2 |  |



<a name="paas-application-v1-ApplicationKind"></a>

### ApplicationKind
ApplicationKind selects what the Application runs (ADR-0085). Unspecified means WEB.

| Name | Number | Description |
| ---- | ------ | ----------- |
| APPLICATION_KIND_UNSPECIFIED | 0 |  |
| APPLICATION_KIND_WEB | 1 |  |
| APPLICATION_KIND_WORKER | 2 |  |



<a name="paas-application-v1-ScalingMetric"></a>

### ScalingMetric
ScalingMetric selects the resource the autoscaler follows.

| Name | Number | Description |
| ---- | ------ | ----------- |
| SCALING_METRIC_UNSPECIFIED | 0 |  |
| SCALING_METRIC_CPU | 1 |  |
| SCALING_METRIC_MEMORY | 2 |  |


 

 


<a name="paas-application-v1-ApplicationService"></a>

### ApplicationService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateApplication | [CreateApplicationRequest](#paas-application-v1-CreateApplicationRequest) | [Application](#paas-application-v1-Application) |  |
| GetApplication | [GetApplicationRequest](#paas-application-v1-GetApplicationRequest) | [Application](#paas-application-v1-Application) |  |
| ListApplications | [ListApplicationsRequest](#paas-application-v1-ListApplicationsRequest) | [ListApplicationsResponse](#paas-application-v1-ListApplicationsResponse) |  |
| UpdateApplication | [UpdateApplicationRequest](#paas-application-v1-UpdateApplicationRequest) | [Application](#paas-application-v1-Application) |  |
| RotateWebhookSecret | [RotateWebhookSecretRequest](#paas-application-v1-RotateWebhookSecretRequest) | [RotateWebhookSecretResponse](#paas-application-v1-RotateWebhookSecretResponse) | Deliberately not an MCP tool: the response carries a long-lived secret that keeps working after the agent&#39;s MCP client is removed. |
| SetAutoActivate | [SetAutoActivateRequest](#paas-application-v1-SetAutoActivateRequest) | [SetAutoActivateResponse](#paas-application-v1-SetAutoActivateResponse) |  |
| GetAutoActivate | [GetAutoActivateRequest](#paas-application-v1-GetAutoActivateRequest) | [GetAutoActivateResponse](#paas-application-v1-GetAutoActivateResponse) |  |
| SuspendApplication | [SuspendApplicationRequest](#paas-application-v1-SuspendApplicationRequest) | [Application](#paas-application-v1-Application) |  |
| ResumeApplication | [ResumeApplicationRequest](#paas-application-v1-ResumeApplicationRequest) | [Application](#paas-application-v1-Application) |  |
| DeleteApplication | [DeleteApplicationRequest](#paas-application-v1-DeleteApplicationRequest) | [DeleteApplicationResponse](#paas-application-v1-DeleteApplicationResponse) |  |

 



<a name="paas_application_v1_git_credential-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/application/v1/git_credential.proto



<a name="paas-application-v1-CreateGitCredentialRequest"></a>

### CreateGitCredentialRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| display_name | [string](#string) |  |  |
| type | [GitCredentialType](#paas-application-v1-GitCredentialType) |  |  |
| host | [string](#string) |  |  |
| secret | [GitCredentialSecret](#paas-application-v1-GitCredentialSecret) |  |  |
| github_repository | [GitHubRepositoryRef](#paas-application-v1-GitHubRepositoryRef) |  |  |






<a name="paas-application-v1-DeleteGitCredentialRequest"></a>

### DeleteGitCredentialRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| git_credential_id | [string](#string) |  |  |






<a name="paas-application-v1-DeleteGitCredentialResponse"></a>

### DeleteGitCredentialResponse







<a name="paas-application-v1-GetGitCredentialRequest"></a>

### GetGitCredentialRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| git_credential_id | [string](#string) |  |  |






<a name="paas-application-v1-GitCredential"></a>

### GitCredential
GitCredential is the metadata of a credential. It carries no secret value.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| git_credential_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| display_name | [string](#string) |  |  |
| type | [GitCredentialType](#paas-application-v1-GitCredentialType) |  |  |
| host | [string](#string) |  | The only Git host the credential is ever sent to. |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| github_repository | [GitHubRepositoryRef](#paas-application-v1-GitHubRepositoryRef) |  | GITHUB_APP only: the installation and repository the credential reads. |






<a name="paas-application-v1-GitCredentialSecret"></a>

### GitCredentialSecret
GitCredentialSecret holds the write-only values. Exactly the fields of the
credential&#39;s type must be set.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| username | [string](#string) |  |  |
| token | [string](#string) |  |  |
| ssh_private_key | [string](#string) |  |  |
| known_hosts | [string](#string) |  |  |






<a name="paas-application-v1-GitHubRepositoryRef"></a>

### GitHubRepositoryRef
GitHubRepositoryRef names one repository of a GitHub App installation.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| github_installation_id | [int64](#int64) |  |  |
| repository_id | [int64](#int64) |  |  |
| repository_full_name | [string](#string) |  | Output only: owner/name at the time of selection. |






<a name="paas-application-v1-ListGitCredentialsRequest"></a>

### ListGitCredentialsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-application-v1-ListGitCredentialsResponse"></a>

### ListGitCredentialsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| git_credentials | [GitCredential](#paas-application-v1-GitCredential) | repeated |  |
| next_page_token | [string](#string) |  |  |





 


<a name="paas-application-v1-GitCredentialType"></a>

### GitCredentialType
GitCredentialType is how a credential authenticates.

| Name | Number | Description |
| ---- | ------ | ----------- |
| GIT_CREDENTIAL_TYPE_UNSPECIFIED | 0 |  |
| GIT_CREDENTIAL_TYPE_HTTPS_TOKEN | 1 | HTTPS with a username and an access token (GitHub PAT, GitLab token, ...). |
| GIT_CREDENTIAL_TYPE_SSH_KEY | 2 | SSH with a deploy key and the pinned host key of the Git host. |
| GIT_CREDENTIAL_TYPE_GITHUB_APP | 3 | One repository of a GitHub App installation linked to the Project (ADR-0121). It holds no secret: a read-only token for that repository is minted when a Build starts. |


 

 


<a name="paas-application-v1-GitCredentialService"></a>

### GitCredentialService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateGitCredential | [CreateGitCredentialRequest](#paas-application-v1-CreateGitCredentialRequest) | [GitCredential](#paas-application-v1-GitCredential) |  |
| GetGitCredential | [GetGitCredentialRequest](#paas-application-v1-GetGitCredentialRequest) | [GitCredential](#paas-application-v1-GitCredential) |  |
| ListGitCredentials | [ListGitCredentialsRequest](#paas-application-v1-ListGitCredentialsRequest) | [ListGitCredentialsResponse](#paas-application-v1-ListGitCredentialsResponse) |  |
| DeleteGitCredential | [DeleteGitCredentialRequest](#paas-application-v1-DeleteGitCredentialRequest) | [DeleteGitCredentialResponse](#paas-application-v1-DeleteGitCredentialResponse) |  |

 



<a name="paas_application_v1_github_app-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/application/v1/github_app.proto



<a name="paas-application-v1-CompleteGitHubInstallationRequest"></a>

### CompleteGitHubInstallationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| github_installation_id | [int64](#int64) |  |  |
| code | [string](#string) |  |  |
| state | [string](#string) |  |  |






<a name="paas-application-v1-DeleteGitHubInstallationRequest"></a>

### DeleteGitHubInstallationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| github_installation_id | [int64](#int64) |  |  |






<a name="paas-application-v1-DeleteGitHubInstallationResponse"></a>

### DeleteGitHubInstallationResponse







<a name="paas-application-v1-GetGitHubInstallUrlRequest"></a>

### GetGitHubInstallUrlRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-application-v1-GetGitHubInstallUrlResponse"></a>

### GetGitHubInstallUrlResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| install_url | [string](#string) |  |  |






<a name="paas-application-v1-GitHubInstallation"></a>

### GitHubInstallation



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| github_installation_id | [int64](#int64) |  |  |
| project_id | [string](#string) |  |  |
| account_login | [string](#string) |  |  |
| account_type | [string](#string) |  | &#34;User&#34; or &#34;Organization&#34;. |
| repository_selection | [string](#string) |  | &#34;all&#34; or &#34;selected&#34;. |
| state | [GitHubInstallationState](#paas-application-v1-GitHubInstallationState) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-application-v1-GitHubRepository"></a>

### GitHubRepository



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| repository_id | [int64](#int64) |  |  |
| full_name | [string](#string) |  |  |
| private | [bool](#bool) |  |  |






<a name="paas-application-v1-ListGitHubInstallationsRequest"></a>

### ListGitHubInstallationsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-application-v1-ListGitHubInstallationsResponse"></a>

### ListGitHubInstallationsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| installations | [GitHubInstallation](#paas-application-v1-GitHubInstallation) | repeated |  |






<a name="paas-application-v1-ListGitHubRepositoriesRequest"></a>

### ListGitHubRepositoriesRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| github_installation_id | [int64](#int64) |  |  |






<a name="paas-application-v1-ListGitHubRepositoriesResponse"></a>

### ListGitHubRepositoriesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| repositories | [GitHubRepository](#paas-application-v1-GitHubRepository) | repeated |  |





 


<a name="paas-application-v1-GitHubInstallationState"></a>

### GitHubInstallationState


| Name | Number | Description |
| ---- | ------ | ----------- |
| GIT_HUB_INSTALLATION_STATE_UNSPECIFIED | 0 |  |
| GIT_HUB_INSTALLATION_STATE_ACTIVE | 1 |  |
| GIT_HUB_INSTALLATION_STATE_SUSPENDED | 2 |  |
| GIT_HUB_INSTALLATION_STATE_DELETED | 3 |  |


 

 


<a name="paas-application-v1-GitHubAppService"></a>

### GitHubAppService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| GetGitHubInstallUrl | [GetGitHubInstallUrlRequest](#paas-application-v1-GetGitHubInstallUrlRequest) | [GetGitHubInstallUrlResponse](#paas-application-v1-GetGitHubInstallUrlResponse) |  |
| CompleteGitHubInstallation | [CompleteGitHubInstallationRequest](#paas-application-v1-CompleteGitHubInstallationRequest) | [GitHubInstallation](#paas-application-v1-GitHubInstallation) |  |
| ListGitHubInstallations | [ListGitHubInstallationsRequest](#paas-application-v1-ListGitHubInstallationsRequest) | [ListGitHubInstallationsResponse](#paas-application-v1-ListGitHubInstallationsResponse) |  |
| DeleteGitHubInstallation | [DeleteGitHubInstallationRequest](#paas-application-v1-DeleteGitHubInstallationRequest) | [DeleteGitHubInstallationResponse](#paas-application-v1-DeleteGitHubInstallationResponse) |  |
| ListGitHubRepositories | [ListGitHubRepositoriesRequest](#paas-application-v1-ListGitHubRepositoriesRequest) | [ListGitHubRepositoriesResponse](#paas-application-v1-ListGitHubRepositoriesResponse) |  |

 



<a name="paas_application_v1_job-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/application/v1/job.proto



<a name="paas-application-v1-CreateJobRequest"></a>

### CreateJobRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| settings | [JobSettings](#paas-application-v1-JobSettings) |  |  |
| name | [string](#string) |  |  |
| labels | [CreateJobRequest.LabelsEntry](#paas-application-v1-CreateJobRequest-LabelsEntry) | repeated |  |






<a name="paas-application-v1-CreateJobRequest-LabelsEntry"></a>

### CreateJobRequest.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-application-v1-DeleteJobRequest"></a>

### DeleteJobRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| job_id | [string](#string) |  |  |






<a name="paas-application-v1-DeleteJobResponse"></a>

### DeleteJobResponse







<a name="paas-application-v1-EnvVar"></a>

### EnvVar



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-application-v1-GetJobRequest"></a>

### GetJobRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| job_id | [string](#string) |  |  |






<a name="paas-application-v1-Job"></a>

### Job



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| job_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| settings | [JobSettings](#paas-application-v1-JobSettings) |  |  |
| conditions | [JobCondition](#paas-application-v1-JobCondition) | repeated |  |
| last_schedule_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| last_success_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| name | [string](#string) |  | Name unique within the Environment (DNS-1035 label, up to 40 characters). It cannot be changed after creation (ADR-0130). |
| etag | [string](#string) |  | Opaque version. When passed to UpdateJob, it fails with ABORTED if the resource changed since it was read. Required by UpdateJob (ADR-0130). |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | Derived from conditions (ADR-0136). |
| labels | [Job.LabelsEntry](#paas-application-v1-Job-LabelsEntry) | repeated | ADR-0130 Decision 16. Holds only the reserved key paas.dev/managed-by. |






<a name="paas-application-v1-Job-LabelsEntry"></a>

### Job.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-application-v1-JobCondition"></a>

### JobCondition



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| type | [string](#string) |  |  |
| status | [string](#string) |  |  |
| reason | [string](#string) |  |  |
| message | [string](#string) |  |  |






<a name="paas-application-v1-JobContainer"></a>

### JobContainer



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| command | [string](#string) | repeated |  |
| args | [string](#string) | repeated |  |
| env | [EnvVar](#paas-application-v1-EnvVar) | repeated |  |






<a name="paas-application-v1-JobRun"></a>

### JobRun



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| run_name | [string](#string) |  |  |
| job_id | [string](#string) |  |  |
| trigger | [JobRunTrigger](#paas-application-v1-JobRunTrigger) |  |  |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | RUNNING reports IN_PROGRESS/Running, SUCCEEDED AVAILABLE/Succeeded, FAILED FAILED with the K8s Job condition reason (BackoffLimitExceeded, DeadlineExceeded, ...) (ADR-0136). |
| start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| completion_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| failed_pods | [int32](#int32) |  | Number of Pods that failed and were retried during the run. |






<a name="paas-application-v1-JobSettings"></a>

### JobSettings
JobSettings are the mutable settings shared by CreateJob and UpdateJob.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| display_name | [string](#string) |  |  |
| build_id | [string](#string) |  |  |
| container | [JobContainer](#paas-application-v1-JobContainer) |  |  |
| config_ref | [string](#string) |  |  |
| resources | [ResourceRequirements](#paas-application-v1-ResourceRequirements) |  |  |
| schedule | [string](#string) |  |  |
| concurrency_policy | [JobConcurrencyPolicy](#paas-application-v1-JobConcurrencyPolicy) |  |  |
| starting_deadline_seconds | [int32](#int32) |  |  |
| active_deadline_seconds | [int32](#int32) |  |  |
| backoff_limit | [int32](#int32) |  |  |
| volumes | [VolumeMount](#paas-application-v1-VolumeMount) | repeated |  |






<a name="paas-application-v1-ListJobRunsRequest"></a>

### ListJobRunsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| job_id | [string](#string) |  |  |






<a name="paas-application-v1-ListJobRunsResponse"></a>

### ListJobRunsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| runs | [JobRun](#paas-application-v1-JobRun) | repeated |  |






<a name="paas-application-v1-ListJobsRequest"></a>

### ListJobsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |
| name | [string](#string) |  |  |






<a name="paas-application-v1-ListJobsResponse"></a>

### ListJobsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| jobs | [Job](#paas-application-v1-Job) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-application-v1-RunJobRequest"></a>

### RunJobRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| job_id | [string](#string) |  |  |
| request_id | [string](#string) |  |  |






<a name="paas-application-v1-RunJobResponse"></a>

### RunJobResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| run_name | [string](#string) |  |  |






<a name="paas-application-v1-UpdateJobRequest"></a>

### UpdateJobRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| job_id | [string](#string) |  |  |
| resource | [Job](#paas-application-v1-Job) |  |  |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |





 


<a name="paas-application-v1-JobConcurrencyPolicy"></a>

### JobConcurrencyPolicy
JobConcurrencyPolicy is what a scheduled Job does when its previous run is still going.

| Name | Number | Description |
| ---- | ------ | ----------- |
| JOB_CONCURRENCY_POLICY_UNSPECIFIED | 0 |  |
| JOB_CONCURRENCY_POLICY_FORBID | 1 |  |
| JOB_CONCURRENCY_POLICY_ALLOW | 2 |  |



<a name="paas-application-v1-JobRunTrigger"></a>

### JobRunTrigger


| Name | Number | Description |
| ---- | ------ | ----------- |
| JOB_RUN_TRIGGER_UNSPECIFIED | 0 |  |
| JOB_RUN_TRIGGER_MANUAL | 1 |  |
| JOB_RUN_TRIGGER_SCHEDULE | 2 |  |


 

 


<a name="paas-application-v1-JobService"></a>

### JobService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateJob | [CreateJobRequest](#paas-application-v1-CreateJobRequest) | [Job](#paas-application-v1-Job) |  |
| GetJob | [GetJobRequest](#paas-application-v1-GetJobRequest) | [Job](#paas-application-v1-Job) |  |
| ListJobs | [ListJobsRequest](#paas-application-v1-ListJobsRequest) | [ListJobsResponse](#paas-application-v1-ListJobsResponse) |  |
| UpdateJob | [UpdateJobRequest](#paas-application-v1-UpdateJobRequest) | [Job](#paas-application-v1-Job) |  |
| DeleteJob | [DeleteJobRequest](#paas-application-v1-DeleteJobRequest) | [DeleteJobResponse](#paas-application-v1-DeleteJobResponse) |  |
| RunJob | [RunJobRequest](#paas-application-v1-RunJobRequest) | [RunJobResponse](#paas-application-v1-RunJobResponse) |  |
| ListJobRuns | [ListJobRunsRequest](#paas-application-v1-ListJobRunsRequest) | [ListJobRunsResponse](#paas-application-v1-ListJobRunsResponse) |  |

 



<a name="paas_audit_v1_audit-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/audit/v1/audit.proto



<a name="paas-audit-v1-ArchiveSigningKey"></a>

### ArchiveSigningKey



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key_id | [string](#string) |  | Identifier derived from the public key. It matches key_id in the manifest. |
| public_key_pem | [string](#string) |  | PEM in PKIX format (Ed25519 public key). |






<a name="paas-audit-v1-AuditEvent"></a>

### AuditEvent
Who (actor_type/actor_id), when (occur_time), on what (resource_*), what (action) and with what
result (outcome). Corresponds to one row of audit_events in section 4.1.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| audit_event_id | [string](#string) |  | ULID assigned by the sender when it creates the event. It is sortable by time, serves as the secondary key for keyset pagination, and is also the deduplication key. |
| project_id | [string](#string) |  | Scope. Platform-scope events use the fixed ID of the internal Project. |
| occur_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Time of the operation as claimed by the sending service. The writer verifies the allowed window (7 days in the past, 5 minutes in the future) (section 4.1). |
| record_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Time the writer accepted the event. Ignored in ingest requests; the writer assigns it. |
| actor_type | [ActorType](#paas-audit-v1-ActorType) |  |  |
| actor_id | [string](#string) |  |  |
| action | [string](#string) |  | Dot-separated, with the same naming rule as permission_key (for example &#34;iam.rolebindings.create&#34;). |
| resource_type | [string](#string) |  |  |
| resource_id | [string](#string) |  |  |
| outcome | [Outcome](#paas-audit-v1-Outcome) |  |  |
| source_service | [string](#string) |  | Source determined from the authenticated peer (for example &#34;iam-admin&#34;). The writer verifies that the payload value matches the authenticated claim (section 3.1). |
| trace_id | [string](#string) |  | For correlation with the OTel trace ID (optional). |
| request_id | [string](#string) |  |  |
| metadata | [string](#string) |  | Additional information specific to the action. A JSON string. |






<a name="paas-audit-v1-GetArchiveSigningKeysRequest"></a>

### GetArchiveSigningKeysRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-audit-v1-GetArchiveSigningKeysResponse"></a>

### GetArchiveSigningKeysResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| keys | [ArchiveSigningKey](#paas-audit-v1-ArchiveSigningKey) | repeated | All keys that may have been used for signing. Keys retired by rotation remain so that past manifests can be verified. Empty in deployments without an archive signing key. |






<a name="paas-audit-v1-GetAuditEventRequest"></a>

### GetAuditEventRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  | Events of other Projects are invisible because project_id is matched. |
| audit_event_id | [string](#string) |  |  |






<a name="paas-audit-v1-GetRetentionPolicyRequest"></a>

### GetRetentionPolicyRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-audit-v1-ListAuditEventsRequest"></a>

### ListAuditEventsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  | Required. Audit trail queries always assume a narrowed scope; everything is never returned. |
| start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Optional filters. Unspecified (the default value) means no filtering. |
| end_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| actor_id | [string](#string) |  |  |
| actor_type | [ActorType](#paas-audit-v1-ActorType) |  |  |
| action | [string](#string) |  |  |
| resource_type | [string](#string) |  |  |
| resource_id | [string](#string) |  |  |
| outcome | [Outcome](#paas-audit-v1-Outcome) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  | Opaque encoding of the (occur_time, id) keyset cursor. |






<a name="paas-audit-v1-ListAuditEventsResponse"></a>

### ListAuditEventsResponse
For a few seconds right after a write, the event may not show up because of visibility lag
between ClickHouse replicas. This delay is accepted as part of the specification (chapter 5).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| events | [AuditEvent](#paas-audit-v1-AuditEvent) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-audit-v1-RetentionPolicy"></a>

### RetentionPolicy



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| retention_class | [RetentionClass](#paas-audit-v1-RetentionClass) |  | Retention class applied to new events. It has no effect on existing rows. |
| archive_enabled | [bool](#bool) |  |  |
| update_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| archive_bucket | [string](#string) |  | Name of the Bucket, in the same Project, that is the archive destination (section 4.5). Empty if unset. |
| warnings | [string](#string) | repeated | Set only in the response of UpdateRetentionPolicy: points that need attention although the save succeeded (for example, versioning is disabled on the archive Bucket). Empty in Get/List. |
| etag | [string](#string) |  | Opaque string. Required in resource.etag of UpdateRetentionPolicy, which fails with ABORTED if a changeable field has changed since it was read. |






<a name="paas-audit-v1-UpdateRetentionPolicyRequest"></a>

### UpdateRetentionPolicyRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| resource | [RetentionPolicy](#paas-audit-v1-RetentionPolicy) |  |  |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |
| confirm_archive_disable | [string](#string) |  | Required only when switching archive_enabled from true to false. Set it to the same value as project_id. It confirms that data not yet exported will expire and be lost (section 4.3). |





 


<a name="paas-audit-v1-ActorType"></a>

### ActorType


| Name | Number | Description |
| ---- | ------ | ----------- |
| ACTOR_TYPE_UNSPECIFIED | 0 |  |
| ACTOR_TYPE_USER | 1 |  |
| ACTOR_TYPE_SERVICE_ACCOUNT | 2 |  |
| ACTOR_TYPE_OPERATOR | 3 | Set when an Operator acted on a tenant&#39;s resource through an approved RoleBinding (section 3.4). |



<a name="paas-audit-v1-Outcome"></a>

### Outcome


| Name | Number | Description |
| ---- | ------ | ----------- |
| OUTCOME_UNSPECIFIED | 0 |  |
| OUTCOME_SUCCESS | 1 |  |
| OUTCOME_DENIED | 2 |  |
| OUTCOME_ERROR | 3 |  |



<a name="paas-audit-v1-RetentionClass"></a>

### RetentionClass
One of a finite set of retention classes, determined from the Project&#39;s policy at write time and
part of the partition key (sections 4.1 and 4.2).

| Name | Number | Description |
| ---- | ------ | ----------- |
| RETENTION_CLASS_UNSPECIFIED | 0 |  |
| RETENTION_CLASS_30D | 1 |  |
| RETENTION_CLASS_90D | 2 |  |
| RETENTION_CLASS_365D | 3 |  |


 

 


<a name="paas-audit-v1-AuditService"></a>

### AuditService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListAuditEvents | [ListAuditEventsRequest](#paas-audit-v1-ListAuditEventsRequest) | [ListAuditEventsResponse](#paas-audit-v1-ListAuditEventsResponse) | Runs CheckPermission for audit.read on the target project_id before returning (section 3.2). |
| GetAuditEvent | [GetAuditEventRequest](#paas-audit-v1-GetAuditEventRequest) | [AuditEvent](#paas-audit-v1-AuditEvent) |  |
| GetRetentionPolicy | [GetRetentionPolicyRequest](#paas-audit-v1-GetRetentionPolicyRequest) | [RetentionPolicy](#paas-audit-v1-RetentionPolicy) | Per-Project retention and archive settings (audit_retention_policies in section 4.2). |
| UpdateRetentionPolicy | [UpdateRetentionPolicyRequest](#paas-audit-v1-UpdateRetentionPolicyRequest) | [RetentionPolicy](#paas-audit-v1-RetentionPolicy) | A change of retention_class applies only to new events and deletes no existing data, so it is not marked destructive. However, switching archive_enabled from true to false means that data not yet exported will expire and be lost, so confirm_archive_disable is required (section 4.3; enforced on the server side. No MCP elicitation confirmation is added: most calls to this RPC only change retention_class and are harmless, so destructive:true, which would require confirmation for every call, goes against the design intent (chapter 7)). |
| GetArchiveSigningKeys | [GetArchiveSigningKeysRequest](#paas-audit-v1-GetArchiveSigningKeysRequest) | [GetArchiveSigningKeysResponse](#paas-audit-v1-GetArchiveSigningKeysResponse) | Public keys for verifying the signatures of archive manifests (ADR-0044). The same keys are also written to the bucket as audit/keys/&lt;key_id&gt;.pem, but anyone with write access to the bucket can replace them, so compare them with the keys the platform returns. Authorization is audit.read, the same as ListAuditEvents. |

 



<a name="paas_audit_v1_audit_ingest-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/audit/v1/audit_ingest.proto



<a name="paas-audit-v1-EventResult"></a>

### EventResult



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| audit_event_id | [string](#string) |  | Same as AuditEvent.id of the request. |
| status | [EventStatus](#paas-audit-v1-EventStatus) |  |  |
| reason | [string](#string) |  | Human-readable reason for REJECTED_* (for logs and diagnosis). |






<a name="paas-audit-v1-RecordEventsRequest"></a>

### RecordEventsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| events | [AuditEvent](#paas-audit-v1-AuditEvent) | repeated | recorded_at is assigned by the writer, so a value specified here is ignored. |






<a name="paas-audit-v1-RecordEventsResponse"></a>

### RecordEventsResponse
Returns one result per event, in the same order and number as events.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| results | [EventResult](#paas-audit-v1-EventResult) | repeated |  |





 


<a name="paas-audit-v1-EventStatus"></a>

### EventStatus


| Name | Number | Description |
| ---- | ------ | ----------- |
| EVENT_STATUS_UNSPECIFIED | 0 |  |
| EVENT_STATUS_ACCEPTED | 1 | The commit to ClickHouse succeeded. |
| EVENT_STATUS_REJECTED_VALIDATION | 2 | Validation failed. Resending would not succeed, so the sender does not resend. |


 

 


<a name="paas-audit-v1-AuditIngestService"></a>

### AuditIngestService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| RecordEvents | [RecordEventsRequest](#paas-audit-v1-RecordEventsRequest) | [RecordEventsResponse](#paas-audit-v1-RecordEventsResponse) | Senders record in batches. Success is returned only after the commit to ClickHouse (group commit). The ingest RPC has no MCP tool. |

 



<a name="paas_build_v1_build-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/build/v1/build.proto



<a name="paas-build-v1-Build"></a>

### Build



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| build_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |
| destination_repository | [string](#string) |  |  |
| source | [BuildSource](#paas-build-v1-BuildSource) |  |  |
| builder | [Builder](#paas-build-v1-Builder) |  |  |
| timeout_seconds | [int32](#int32) |  |  |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | PENDING/RUNNING report IN_PROGRESS (reason Pending/Running), SUCCEEDED reports AVAILABLE, FAILED carries the failure reason (ADR-0136). |
| image_ref | [string](#string) |  | The image on success (pinned by digest). |
| resolved_commit | [string](#string) |  |  |
| logs_ref | [string](#string) |  |  |
| start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| completion_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| conditions | [BuildCondition](#paas-build-v1-BuildCondition) | repeated |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-build-v1-BuildCondition"></a>

### BuildCondition



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| type | [string](#string) |  |  |
| status | [string](#string) |  |  |
| reason | [string](#string) |  |  |
| message | [string](#string) |  |  |






<a name="paas-build-v1-BuildSource"></a>

### BuildSource
BuildSource is the input of a Build. Exactly one variant is set.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| git | [GitSource](#paas-build-v1-GitSource) |  |  |
| tarball_object_ref | [string](#string) |  | The value CreateSourceUpload returned, for the same Project. |
| existing_image | [string](#string) |  |  |
| inline | [InlineSource](#paas-build-v1-InlineSource) |  | Only DeployFunction accepts it; TriggerBuild rejects it (ADR-0114). |






<a name="paas-build-v1-CancelBuildRequest"></a>

### CancelBuildRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| build_id | [string](#string) |  |  |






<a name="paas-build-v1-CreateSourceUploadRequest"></a>

### CreateSourceUploadRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| size_bytes | [int64](#int64) |  |  |
| sha256 | [string](#string) |  |  |






<a name="paas-build-v1-FollowBuildLogsRequest"></a>

### FollowBuildLogsRequest
FollowBuildLogsRequest names the Build whose log to stream; it has the same fields as
GetBuildLogsRequest. The stream ends when the Build&#39;s containers have finished.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| build_id | [string](#string) |  |  |






<a name="paas-build-v1-FollowBuildLogsResponse"></a>

### FollowBuildLogsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| content | [string](#string) |  | A piece of the log in the order GetBuildLogs would return it, each container under a &#34;==&gt; name &lt;==&#34; heading. Pieces end on line boundaries. |






<a name="paas-build-v1-GetBuildLogsRequest"></a>

### GetBuildLogsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| build_id | [string](#string) |  |  |






<a name="paas-build-v1-GetBuildLogsResponse"></a>

### GetBuildLogsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| content | [string](#string) |  | string, not bytes: MCP renders the response as JSON, where bytes would become base64 that a model cannot read. The server replaces invalid UTF-8 sequences with U&#43;FFFD, since container output is not guaranteed valid. |






<a name="paas-build-v1-GetBuildRequest"></a>

### GetBuildRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| build_id | [string](#string) |  |  |






<a name="paas-build-v1-GitSource"></a>

### GitSource



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| url | [string](#string) |  |  |
| ref | [string](#string) |  |  |
| credential_ref | [string](#string) |  |  |
| context_dir | [string](#string) |  |  |
| dockerfile_path | [string](#string) |  |  |






<a name="paas-build-v1-InlineFile"></a>

### InlineFile



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| path | [string](#string) |  |  |
| content | [string](#string) |  |  |






<a name="paas-build-v1-InlineSource"></a>

### InlineSource
InlineSource carries the source files in the request itself (ADR-0114).
At most 16 files and 64 KiB in total; only DeployFunction accepts it.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| files | [InlineFile](#paas-build-v1-InlineFile) | repeated |  |






<a name="paas-build-v1-ListBuildsRequest"></a>

### ListBuildsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-build-v1-ListBuildsResponse"></a>

### ListBuildsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| builds | [Build](#paas-build-v1-Build) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-build-v1-SourceUpload"></a>

### SourceUpload



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| tarball_object_ref | [string](#string) |  | Pass as BuildSource.tarball_object_ref. |
| upload_url | [string](#string) |  | HTTP PUT the file here. Anyone holding the URL can upload until expire_time. |
| expire_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-build-v1-TriggerBuildRequest"></a>

### TriggerBuildRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |
| destination_repository | [string](#string) |  |  |
| source | [BuildSource](#paas-build-v1-BuildSource) |  |  |
| builder | [Builder](#paas-build-v1-Builder) |  |  |
| timeout_seconds | [int32](#int32) |  |  |
| request_id | [string](#string) |  |  |





 


<a name="paas-build-v1-Builder"></a>

### Builder


| Name | Number | Description |
| ---- | ------ | ----------- |
| BUILDER_UNSPECIFIED | 0 |  |
| BUILDER_BUILDPACKS | 1 |  |
| BUILDER_BUILDKIT | 2 |  |


 

 


<a name="paas-build-v1-BuildService"></a>

### BuildService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateSourceUpload | [CreateSourceUploadRequest](#paas-build-v1-CreateSourceUploadRequest) | [SourceUpload](#paas-build-v1-SourceUpload) | ADR-0164. Local source without a git repository. |
| TriggerBuild | [TriggerBuildRequest](#paas-build-v1-TriggerBuildRequest) | [Build](#paas-build-v1-Build) |  |
| GetBuild | [GetBuildRequest](#paas-build-v1-GetBuildRequest) | [Build](#paas-build-v1-Build) |  |
| CancelBuild | [CancelBuildRequest](#paas-build-v1-CancelBuildRequest) | [Build](#paas-build-v1-Build) |  |
| GetBuildLogs | [GetBuildLogsRequest](#paas-build-v1-GetBuildLogsRequest) | [GetBuildLogsResponse](#paas-build-v1-GetBuildLogsResponse) |  |
| FollowBuildLogs | [FollowBuildLogsRequest](#paas-build-v1-FollowBuildLogsRequest) | [FollowBuildLogsResponse](#paas-build-v1-FollowBuildLogsResponse) stream | Not an MCP tool: MCP returns one response per call (ADR-0138). |
| ListBuilds | [ListBuildsRequest](#paas-build-v1-ListBuildsRequest) | [ListBuildsResponse](#paas-build-v1-ListBuildsResponse) |  |

 



<a name="paas_common_v1_limits-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/common/v1/limits.proto



<a name="paas-common-v1-ResourceLimit"></a>

### ResourceLimit
ResourceLimit is one per-Project count limit and how much of it is used
(IMP-48). Each service reports the limits it enforces itself from its own
GetLimits RPC; the CLI and Console gather them.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| resource | [string](#string) |  | Plural resource name as the CLI shows it, e.g. &#34;topics&#34;, &#34;subscriptions&#34;, &#34;custom_domains&#34;, &#34;buckets&#34;. |
| limit | [int32](#int32) |  | Maximum number of live resources of this kind in the Project. |
| used | [int32](#int32) |  | Number of live resources the Project has now. Resources being deleted may still count while they take up the slot. |





 

 

 

 



<a name="paas_config_v1_config-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/config/v1/config.proto



<a name="paas-config-v1-ConfigRevision"></a>

### ConfigRevision



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| config_name | [string](#string) |  |  |
| revision | [int32](#int32) |  |  |
| data | [ConfigRevision.DataEntry](#paas-config-v1-ConfigRevision-DataEntry) | repeated |  |
| secret_refs | [SecretRef](#paas-config-v1-SecretRef) | repeated |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| database_refs | [DatabaseRef](#paas-config-v1-DatabaseRef) | repeated |  |
| kv_refs | [KVRef](#paas-config-v1-KVRef) | repeated |  |






<a name="paas-config-v1-ConfigRevision-DataEntry"></a>

### ConfigRevision.DataEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-config-v1-CreateConfigRevisionRequest"></a>

### CreateConfigRevisionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| config_name | [string](#string) |  |  |
| data | [CreateConfigRevisionRequest.DataEntry](#paas-config-v1-CreateConfigRevisionRequest-DataEntry) | repeated |  |
| secret_refs | [SecretRef](#paas-config-v1-SecretRef) | repeated |  |
| database_refs | [DatabaseRef](#paas-config-v1-DatabaseRef) | repeated |  |
| kv_refs | [KVRef](#paas-config-v1-KVRef) | repeated |  |






<a name="paas-config-v1-CreateConfigRevisionRequest-DataEntry"></a>

### CreateConfigRevisionRequest.DataEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-config-v1-DatabaseRef"></a>

### DatabaseRef
DatabaseRef exposes one credential of a Database in the same Environment as
the environment variable `name`. The value is never copied into the config:
the Pod reads it from the Database&#39;s own Secret (database-service-design.md chapter 6).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| database_id | [string](#string) |  |  |
| key | [string](#string) |  |  |






<a name="paas-config-v1-DeleteConfigRevisionRequest"></a>

### DeleteConfigRevisionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| config_revision_name | [string](#string) |  |  |






<a name="paas-config-v1-DeleteConfigRevisionResponse"></a>

### DeleteConfigRevisionResponse







<a name="paas-config-v1-GetConfigRevisionRequest"></a>

### GetConfigRevisionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| config_revision_name | [string](#string) |  |  |






<a name="paas-config-v1-KVRef"></a>

### KVRef
KVRef exposes one value of a KVStore in the same Environment as the environment variable
`name`. As with DatabaseRef the value is never copied into the config: the Pod reads it from the
KVStore&#39;s connection Secret (kv-service-design.md chapter 5).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| kv_store_id | [string](#string) |  |  |
| key | [string](#string) |  |  |






<a name="paas-config-v1-ListConfigRevisionsRequest"></a>

### ListConfigRevisionsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| config_name | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-config-v1-ListConfigRevisionsResponse"></a>

### ListConfigRevisionsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| config_revisions | [ConfigRevision](#paas-config-v1-ConfigRevision) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-config-v1-SecretRef"></a>

### SecretRef
SecretRef exposes one version of a secret of the same Project (Secret Service) as the
environment variable `name`. The value is copied when the revision is created: disabling or
destroying the version later does not take it back from workloads.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| secret | [string](#string) |  |  |
| version | [int32](#int32) |  |  |





 

 

 


<a name="paas-config-v1-ConfigService"></a>

### ConfigService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateConfigRevision | [CreateConfigRevisionRequest](#paas-config-v1-CreateConfigRevisionRequest) | [ConfigRevision](#paas-config-v1-ConfigRevision) |  |
| GetConfigRevision | [GetConfigRevisionRequest](#paas-config-v1-GetConfigRevisionRequest) | [ConfigRevision](#paas-config-v1-ConfigRevision) |  |
| ListConfigRevisions | [ListConfigRevisionsRequest](#paas-config-v1-ListConfigRevisionsRequest) | [ListConfigRevisionsResponse](#paas-config-v1-ListConfigRevisionsResponse) |  |
| DeleteConfigRevision | [DeleteConfigRevisionRequest](#paas-config-v1-DeleteConfigRevisionRequest) | [DeleteConfigRevisionResponse](#paas-config-v1-DeleteConfigRevisionResponse) |  |

 



<a name="paas_database_v1_database-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/database/v1/database.proto



<a name="paas-database-v1-Backup"></a>

### Backup



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| backup_id | [string](#string) |  | backup_id is the name of the backup. |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | PENDING and RUNNING report IN_PROGRESS, COMPLETED AVAILABLE; a failed backup carries its error in status.message (ADR-0136). |
| manual | [bool](#bool) |  | manual is true for a backup started with TriggerBackup. |
| start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| stop_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-database-v1-ConnectionInfo"></a>

### ConnectionInfo
ConnectionInfo never holds the password. It is reachable only from inside the Environment.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| host | [string](#string) |  |  |
| port | [int32](#int32) |  |  |
| dbname | [string](#string) |  |  |
| user | [string](#string) |  |  |
| ca_cert | [string](#string) |  | ca_cert is the PEM CA that signs the server certificate, for sslmode=verify-full. |
| uri | [string](#string) |  | uri is a connection URI with no password. |






<a name="paas-database-v1-CreateDatabaseRequest"></a>

### CreateDatabaseRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| display_name | [string](#string) |  | display_name is for people; 1-128 characters. Defaults to name when empty. |
| version | [string](#string) |  | version is the PostgreSQL major version: &#34;16&#34;, &#34;17&#34;, &#34;18&#34; or &#34;19&#34;. Defaults to &#34;17&#34; when empty. |
| plan | [DatabasePlan](#paas-database-v1-DatabasePlan) |  |  |
| storage_gb | [int32](#int32) |  | storage_gb is required: 1 up to the plan&#39;s cap (nano 10, small 100, medium 500). There is no default; omitting it fails with &#34;storage_gb must be at least 1&#34;. |
| high_availability | [bool](#bool) |  |  |
| deletion_protection | [bool](#bool) | optional | deletion_protection defaults to true when omitted; send false explicitly to allow DeleteDatabase. |
| restore_from | [RestoreFrom](#paas-database-v1-RestoreFrom) |  | restore_from creates the Database from another Database&#39;s backups instead of empty (ADR-0118: a restore is always a new Database). Needs database.databases.restore as well. |
| name | [string](#string) |  | name is unique within the Environment: a DNS-1035 label (lowercase letters, digits, hyphens; starts with a letter) of at most 40 characters. Cannot be changed later (ADR-0130). |
| labels | [CreateDatabaseRequest.LabelsEntry](#paas-database-v1-CreateDatabaseRequest-LabelsEntry) | repeated |  |
| extensions | [string](#string) | repeated | See Database.extensions. A restore also gets the extensions of the Database it restores. |






<a name="paas-database-v1-CreateDatabaseRequest-LabelsEntry"></a>

### CreateDatabaseRequest.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-database-v1-Database"></a>

### Database



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| database_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| display_name | [string](#string) |  |  |
| engine | [DatabaseEngine](#paas-database-v1-DatabaseEngine) |  |  |
| version | [string](#string) |  | version is the PostgreSQL major version: &#34;16&#34;, &#34;17&#34;, &#34;18&#34; or &#34;19&#34;. |
| plan | [DatabasePlan](#paas-database-v1-DatabasePlan) |  |  |
| storage_gb | [int32](#int32) |  |  |
| high_availability | [bool](#bool) |  | high_availability runs three instances with one synchronous replica. |
| suspended | [bool](#bool) |  | suspended is true while the Database is (being) stopped. |
| deletion_protection | [bool](#bool) |  |  |
| status | [DatabaseStatus](#paas-database-v1-DatabaseStatus) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| name | [string](#string) |  | Name unique within the Environment (DNS-1035 label, up to 40 characters). It cannot be changed after creation (ADR-0130). |
| etag | [string](#string) |  | Opaque version. When passed to UpdateDatabase, it fails with ABORTED if the resource changed since it was read. Required by UpdateDatabase (ADR-0130). |
| labels | [Database.LabelsEntry](#paas-database-v1-Database-LabelsEntry) | repeated | ADR-0130 Decision 16. Holds only the reserved key paas.dev/managed-by. |
| extensions | [string](#string) | repeated | PostgreSQL extensions the platform enables, by their own names; only &#34;vector&#34; (pgvector) is supported. The owner creates trusted extensions (pgcrypto, uuid-ossp, pg_trgm, citext, hstore, ...) with CREATE EXTENSION; vector needs superuser. They can only be added: dropping one would drop the columns that use it. |






<a name="paas-database-v1-Database-LabelsEntry"></a>

### Database.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-database-v1-DatabaseCredentials"></a>

### DatabaseCredentials



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| user | [string](#string) |  |  |
| password | [string](#string) |  |  |
| uri | [string](#string) |  | uri is a connection URI that embeds the password. |






<a name="paas-database-v1-DatabaseEndpoint"></a>

### DatabaseEndpoint



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| host | [string](#string) |  |  |
| port | [int32](#int32) |  |  |






<a name="paas-database-v1-DatabaseStatus"></a>

### DatabaseStatus



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| phase | [paas.common.v1.ResourcePhase](#paas-common-v1-ResourcePhase) |  | PROVISIONING and UPDATING report IN_PROGRESS (UPDATING covers a rolling update, a plan or HA change, a major upgrade, a stop or start in flight and a volume resize; reason says which), READY AVAILABLE (ADR-0136). |
| reason | [string](#string) |  | reason and message come from the Ready condition: Provisioning, Updating, Resizing, Stopping, Starting, Stopped, ClusterUnrecoverable, BackupNotConfigured or Deleting. |
| message | [string](#string) |  |  |
| endpoint | [DatabaseEndpoint](#paas-database-v1-DatabaseEndpoint) |  | endpoint is the in-cluster read-write Service; empty until it exists. |
| ready_instances | [int32](#int32) |  |  |
| last_successful_backup_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| earliest_recovery_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-database-v1-DatabaseUsage"></a>

### DatabaseUsage
DatabaseUsage is the Database&#39;s footprint. storage_used_bytes and connections come from the
running primary and are absent while there is nothing to measure: the Database is stopped, or
its metrics have not been scraped yet. storage_used_bytes is the size of the databases, not
of the volume: WAL is not counted.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| storage_provisioned_gb | [int32](#int32) |  |  |
| storage_used_bytes | [int64](#int64) | optional |  |
| connections | [int32](#int32) | optional |  |
| sample_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | sample_time is when the measurement was taken; absent with the measurement. |
| last_successful_backup_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-database-v1-DeleteDatabaseRequest"></a>

### DeleteDatabaseRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| database_id | [string](#string) |  |  |






<a name="paas-database-v1-DeleteDatabaseResponse"></a>

### DeleteDatabaseResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| referencing_config_revisions | [string](#string) | repeated | referencing_config_revisions are the ConfigRevisions (names) whose database_refs point at the deleted Database. They are not blocked: a Pod that still pins one fails to start. |






<a name="paas-database-v1-GetConnectionInfoRequest"></a>

### GetConnectionInfoRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| database_id | [string](#string) |  |  |






<a name="paas-database-v1-GetDatabaseRequest"></a>

### GetDatabaseRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| database_id | [string](#string) |  |  |






<a name="paas-database-v1-GetLimitsRequest"></a>

### GetLimitsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-database-v1-GetLimitsResponse"></a>

### GetLimitsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| limits | [paas.common.v1.ResourceLimit](#paas-common-v1-ResourceLimit) | repeated | &#34;databases&#34; and &#34;database_storage_gb&#34; (in GB, counted over every Environment). |






<a name="paas-database-v1-GetUsageRequest"></a>

### GetUsageRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| database_id | [string](#string) |  |  |






<a name="paas-database-v1-ListBackupsRequest"></a>

### ListBackupsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| database_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-database-v1-ListBackupsResponse"></a>

### ListBackupsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| backups | [Backup](#paas-database-v1-Backup) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-database-v1-ListDatabasesRequest"></a>

### ListDatabasesRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |
| name | [string](#string) |  | name returns only the Database with this name; empty lists all. |






<a name="paas-database-v1-ListDatabasesResponse"></a>

### ListDatabasesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| databases | [Database](#paas-database-v1-Database) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-database-v1-ListRestorePointsRequest"></a>

### ListRestorePointsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| database_id | [string](#string) |  |  |






<a name="paas-database-v1-ReadDatabaseCredentialsRequest"></a>

### ReadDatabaseCredentialsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| database_id | [string](#string) |  |  |






<a name="paas-database-v1-RestoreFrom"></a>

### RestoreFrom
RestoreFrom names the Database whose backups seed a new one. The source must belong to the
same Project. The new Database runs the source&#39;s PostgreSQL major version and gets at least
its storage.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| database_id | [string](#string) |  |  |
| target_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | target_time is the point in time to recover to, within the source&#39;s restore points. Omitted means the latest. |






<a name="paas-database-v1-RestorePoints"></a>

### RestorePoints
RestorePoints bounds the target_time a restore accepts. The upper bound is not reported: it is
the last WAL segment archived, which the operator does not publish, so a target past it makes
the restore fail (the new Database goes FAILED) instead of being refused up front.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| earliest_recovery_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | earliest_recovery_time is the oldest point in time that can be restored to; absent while the Database has no successful backup. |
| last_successful_backup_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-database-v1-RotateDatabaseCredentialsRequest"></a>

### RotateDatabaseCredentialsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| database_id | [string](#string) |  |  |






<a name="paas-database-v1-RotateDatabaseCredentialsResponse"></a>

### RotateDatabaseCredentialsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| referencing_config_revisions | [string](#string) | repeated | referencing_config_revisions are the ConfigRevisions (names) that expose this Database&#39;s credentials. Pods running from a Release or FunctionVersion that pins one keep the old password until they are restarted; a FunctionVersion needs a new version. |






<a name="paas-database-v1-StartDatabaseRequest"></a>

### StartDatabaseRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| database_id | [string](#string) |  |  |






<a name="paas-database-v1-StopDatabaseRequest"></a>

### StopDatabaseRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| database_id | [string](#string) |  |  |






<a name="paas-database-v1-TriggerBackupRequest"></a>

### TriggerBackupRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| database_id | [string](#string) |  |  |






<a name="paas-database-v1-UpdateDatabaseRequest"></a>

### UpdateDatabaseRequest
UpdateDatabaseRequest changes the fields named in update_mask, taken from
resource. Updatable paths: display_name, version, plan, storage_gb,
high_availability, deletion_protection. suspended is changed with
StopDatabase/StartDatabase. name is immutable.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| database_id | [string](#string) |  |  |
| resource | [Database](#paas-database-v1-Database) |  |  |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |





 


<a name="paas-database-v1-DatabaseEngine"></a>

### DatabaseEngine


| Name | Number | Description |
| ---- | ------ | ----------- |
| DATABASE_ENGINE_UNSPECIFIED | 0 |  |
| DATABASE_ENGINE_POSTGRES | 1 |  |



<a name="paas-database-v1-DatabasePlan"></a>

### DatabasePlan
DatabasePlan is a fixed CPU/memory/max-storage/max_connections tuple
(database-service-design.md chapter 4).

| Name | Number | Description |
| ---- | ------ | ----------- |
| DATABASE_PLAN_UNSPECIFIED | 0 |  |
| DATABASE_PLAN_NANO | 1 |  |
| DATABASE_PLAN_SMALL | 2 |  |
| DATABASE_PLAN_MEDIUM | 3 |  |


 

 


<a name="paas-database-v1-DatabaseService"></a>

### DatabaseService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateDatabase | [CreateDatabaseRequest](#paas-database-v1-CreateDatabaseRequest) | [Database](#paas-database-v1-Database) |  |
| GetDatabase | [GetDatabaseRequest](#paas-database-v1-GetDatabaseRequest) | [Database](#paas-database-v1-Database) |  |
| ListDatabases | [ListDatabasesRequest](#paas-database-v1-ListDatabasesRequest) | [ListDatabasesResponse](#paas-database-v1-ListDatabasesResponse) |  |
| GetLimits | [GetLimitsRequest](#paas-database-v1-GetLimitsRequest) | [GetLimitsResponse](#paas-database-v1-GetLimitsResponse) |  |
| UpdateDatabase | [UpdateDatabaseRequest](#paas-database-v1-UpdateDatabaseRequest) | [Database](#paas-database-v1-Database) | UpdateDatabase changes only the fields named in update_mask. |
| DeleteDatabase | [DeleteDatabaseRequest](#paas-database-v1-DeleteDatabaseRequest) | [DeleteDatabaseResponse](#paas-database-v1-DeleteDatabaseResponse) |  |
| StopDatabase | [StopDatabaseRequest](#paas-database-v1-StopDatabaseRequest) | [Database](#paas-database-v1-Database) | StopDatabase hibernates the Database: its Pods are removed, its volumes stay. |
| StartDatabase | [StartDatabaseRequest](#paas-database-v1-StartDatabaseRequest) | [Database](#paas-database-v1-Database) |  |
| GetConnectionInfo | [GetConnectionInfoRequest](#paas-database-v1-GetConnectionInfoRequest) | [ConnectionInfo](#paas-database-v1-ConnectionInfo) | GetConnectionInfo returns how to reach the Database, without the password. |
| ReadDatabaseCredentials | [ReadDatabaseCredentialsRequest](#paas-database-v1-ReadDatabaseCredentialsRequest) | [DatabaseCredentials](#paas-database-v1-DatabaseCredentials) | ReadDatabaseCredentials returns the owner&#39;s password in plaintext. Every call is audited. |
| RotateDatabaseCredentials | [RotateDatabaseCredentialsRequest](#paas-database-v1-RotateDatabaseCredentialsRequest) | [RotateDatabaseCredentialsResponse](#paas-database-v1-RotateDatabaseCredentialsResponse) | RotateDatabaseCredentials replaces the owner&#39;s password. Pods that were handed the old value keep it until they restart. |
| ListBackups | [ListBackupsRequest](#paas-database-v1-ListBackupsRequest) | [ListBackupsResponse](#paas-database-v1-ListBackupsResponse) | ListBackups pages through the Database&#39;s base backups, scheduled and manual. |
| TriggerBackup | [TriggerBackupRequest](#paas-database-v1-TriggerBackupRequest) | [Backup](#paas-database-v1-Backup) | TriggerBackup starts a base backup now, in addition to the daily one. |
| ListRestorePoints | [ListRestorePointsRequest](#paas-database-v1-ListRestorePointsRequest) | [RestorePoints](#paas-database-v1-RestorePoints) | ListRestorePoints says how far back the Database can be restored to. |
| GetUsage | [GetUsageRequest](#paas-database-v1-GetUsageRequest) | [DatabaseUsage](#paas-database-v1-DatabaseUsage) | GetUsage reports the Database&#39;s storage and connection use. |

 



<a name="paas_events_v1_project_services-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/events/v1/project_services.proto



<a name="paas-events-v1-ProjectServicesChanged"></a>

### ProjectServicesChanged
ProjectServicesChanged is published by Project Service to NATS JetStream
(ADR-0100) on subject paas.project.services.&lt;project_id&gt; whenever a Project&#39;s
set of enabled services changes. It carries the whole current set rather
than a delta, and the stream keeps only the latest message per subject, so
replaying it yields every Project&#39;s current enabled services.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| enabled_services | [string](#string) | repeated | enabled_services is every service enabled on the Project (empty once the last one is disabled). |
| services_version | [int64](#int64) |  | services_version increases on every change of the Project&#39;s enabled services. Consumers ignore an event whose version is not greater than the one they already hold, which makes duplicate and out-of-order delivery harmless. |
| occur_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |





 

 

 

 



<a name="paas_events_v1_project_state-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/events/v1/project_state.proto



<a name="paas-events-v1-ProjectStateChanged"></a>

### ProjectStateChanged
ProjectStateChanged is published by Project Service to NATS JetStream
(ADR-0090) on subject paas.project.state.&lt;project_id&gt; whenever a Project&#39;s
lifecycle state changes. The stream keeps only the latest message per
subject, so replaying it yields every Project&#39;s current state.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| state | [ProjectLifecycleState](#paas-events-v1-ProjectLifecycleState) |  |  |
| state_version | [int64](#int64) |  | state_version increases by one on every transition of the Project. Consumers ignore an event whose version is not greater than the one they already hold, which makes duplicate and out-of-order delivery harmless. |
| occur_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |





 


<a name="paas-events-v1-ProjectLifecycleState"></a>

### ProjectLifecycleState


| Name | Number | Description |
| ---- | ------ | ----------- |
| PROJECT_LIFECYCLE_STATE_UNSPECIFIED | 0 |  |
| PROJECT_LIFECYCLE_STATE_ACTIVE | 1 |  |
| PROJECT_LIFECYCLE_STATE_DELETE_REQUESTED | 2 |  |
| PROJECT_LIFECYCLE_STATE_DELETING | 3 |  |
| PROJECT_LIFECYCLE_STATE_DELETED | 4 |  |


 

 

 



<a name="paas_function_v1_function-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/function/v1/function.proto



<a name="paas-function-v1-ActivateFunctionVersionRequest"></a>

### ActivateFunctionVersionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| function_id | [string](#string) |  |  |
| function_version_id | [string](#string) |  |  |






<a name="paas-function-v1-CreateFunctionRequest"></a>

### CreateFunctionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| settings | [FunctionSettings](#paas-function-v1-FunctionSettings) |  |  |
| labels | [CreateFunctionRequest.LabelsEntry](#paas-function-v1-CreateFunctionRequest-LabelsEntry) | repeated |  |






<a name="paas-function-v1-CreateFunctionRequest-LabelsEntry"></a>

### CreateFunctionRequest.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-function-v1-CreateFunctionVersionRequest"></a>

### CreateFunctionVersionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| function_id | [string](#string) |  |  |
| build_id | [string](#string) |  |  |
| entry_point | [string](#string) |  |  |
| container | [FunctionContainer](#paas-function-v1-FunctionContainer) |  |  |
| config_ref | [string](#string) |  |  |
| request_id | [string](#string) |  |  |






<a name="paas-function-v1-DeleteFunctionRequest"></a>

### DeleteFunctionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| function_id | [string](#string) |  |  |






<a name="paas-function-v1-DeleteFunctionResponse"></a>

### DeleteFunctionResponse







<a name="paas-function-v1-DeployFunctionRequest"></a>

### DeployFunctionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| function_id | [string](#string) |  |  |
| source | [paas.build.v1.BuildSource](#paas-build-v1-BuildSource) |  |  |
| entry_point | [string](#string) |  |  |
| runtime | [string](#string) |  |  |
| container | [FunctionContainer](#paas-function-v1-FunctionContainer) |  |  |
| config_ref | [string](#string) |  |  |
| request_id | [string](#string) |  |  |






<a name="paas-function-v1-DeployFunctionResponse"></a>

### DeployFunctionResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| build_id | [string](#string) |  |  |
| function_version_id | [string](#string) |  | Set if already created. It is usually empty because it is created after the Build completes. |






<a name="paas-function-v1-Function"></a>

### Function



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| function_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| name | [string](#string) |  | Name unique within the Environment (DNS-1035 label, up to 40 characters). It shares the namespace with Applications (ADR-0130). It is the basis of the host name (ADR-0080). It cannot be changed after creation. |
| settings | [FunctionSettings](#paas-function-v1-FunctionSettings) |  |  |
| active_version_ref | [string](#string) |  | Empty means not deployed. Deploy and Rollback are expressed only by rewriting this. |
| current_version_ref | [string](#string) |  | The Version actually receiving traffic. It can temporarily differ from active_version_ref. |
| hostname | [string](#string) |  | `&lt;name&gt;-&lt;hash&gt;.&lt;apps-domain&gt;`. The value the Orchestrator recorded in status; empty if not applied yet. |
| conditions | [FunctionCondition](#paas-function-v1-FunctionCondition) | repeated |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| trigger_statuses | [FunctionTriggerStatus](#paas-function-v1-FunctionTriggerStatus) | repeated | State reported by the dispatcher for each trigger in settings.triggers. There is no entry for a trigger with no report yet. |
| etag | [string](#string) |  | Opaque version. When passed to UpdateFunction, it fails with ABORTED if the resource changed since it was read. Required by UpdateFunction (ADR-0130). |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | Derived from conditions; STOPPED/NoActiveVersion until a version is active (ADR-0136). |
| labels | [Function.LabelsEntry](#paas-function-v1-Function-LabelsEntry) | repeated | ADR-0130 Decision 16. Holds only the reserved key paas.dev/managed-by. |






<a name="paas-function-v1-Function-LabelsEntry"></a>

### Function.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-function-v1-FunctionCondition"></a>

### FunctionCondition



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| type | [string](#string) |  |  |
| status | [string](#string) |  |  |
| reason | [string](#string) |  |  |
| message | [string](#string) |  |  |






<a name="paas-function-v1-FunctionContainer"></a>

### FunctionContainer



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| command | [string](#string) | repeated |  |
| args | [string](#string) | repeated |  |
| env | [paas.application.v1.EnvVar](#paas-application-v1-EnvVar) | repeated |  |






<a name="paas-function-v1-FunctionScaling"></a>

### FunctionScaling



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| min_instances | [int32](#int32) |  |  |
| max_instances | [int32](#int32) |  |  |






<a name="paas-function-v1-FunctionSchedule"></a>

### FunctionSchedule



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| cron | [string](#string) |  |  |
| method | [string](#string) |  |  |
| path | [string](#string) |  |  |
| headers | [FunctionSchedule.HeadersEntry](#paas-function-v1-FunctionSchedule-HeadersEntry) | repeated |  |
| body | [string](#string) |  |  |






<a name="paas-function-v1-FunctionSchedule-HeadersEntry"></a>

### FunctionSchedule.HeadersEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-function-v1-FunctionSettings"></a>

### FunctionSettings
FunctionSettings are the mutable settings shared by CreateFunction and UpdateFunction.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| display_name | [string](#string) |  |  |
| concurrency | [int32](#int32) |  |  |
| timeout_seconds | [int32](#int32) |  |  |
| scaling | [FunctionScaling](#paas-function-v1-FunctionScaling) |  |  |
| resources | [paas.application.v1.ResourceRequirements](#paas-application-v1-ResourceRequirements) |  |  |
| invocation_auth | [FunctionAuth](#paas-function-v1-FunctionAuth) |  |  |
| schedules | [FunctionSchedule](#paas-function-v1-FunctionSchedule) | repeated |  |
| triggers | [FunctionTrigger](#paas-function-v1-FunctionTrigger) | repeated |  |






<a name="paas-function-v1-FunctionTrigger"></a>

### FunctionTrigger



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| type | [FunctionTriggerType](#paas-function-v1-FunctionTriggerType) |  |  |
| topic | [string](#string) |  |  |
| subscription | [string](#string) |  |  |
| batch_size | [int32](#int32) |  |  |
| path | [string](#string) |  |  |






<a name="paas-function-v1-FunctionTriggerStatus"></a>

### FunctionTriggerStatus
FunctionTriggerStatus is what the trigger dispatcher last observed about one
FunctionTrigger. A trigger the dispatcher has not reported on yet has none.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| state | [string](#string) |  |  |
| message | [string](#string) |  |  |
| last_transition_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| last_dropped_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-function-v1-FunctionVersion"></a>

### FunctionVersion



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| function_version_id | [string](#string) |  |  |
| function_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| build_id | [string](#string) |  |  |
| entry_point | [string](#string) |  |  |
| container | [FunctionContainer](#paas-function-v1-FunctionContainer) |  |  |
| config_ref | [string](#string) |  |  |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | PENDING reports IN_PROGRESS, READY AVAILABLE, SUPERSEDED STOPPED/Superseded (ADR-0136). |
| conditions | [FunctionCondition](#paas-function-v1-FunctionCondition) | repeated |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-function-v1-GetFunctionRequest"></a>

### GetFunctionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| function_id | [string](#string) |  |  |






<a name="paas-function-v1-GetFunctionSourceRequest"></a>

### GetFunctionSourceRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| function_id | [string](#string) |  |  |
| function_version_id | [string](#string) |  |  |






<a name="paas-function-v1-GetFunctionSourceResponse"></a>

### GetFunctionSourceResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| function_version_id | [string](#string) |  |  |
| files | [paas.build.v1.InlineFile](#paas-build-v1-InlineFile) | repeated |  |
| runtime | [string](#string) |  |  |
| entry_point | [string](#string) |  |  |






<a name="paas-function-v1-GetFunctionVersionRequest"></a>

### GetFunctionVersionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| function_version_id | [string](#string) |  |  |






<a name="paas-function-v1-InvokeFunctionRequest"></a>

### InvokeFunctionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| function_id | [string](#string) |  |  |
| method | [string](#string) |  |  |
| path | [string](#string) |  |  |
| headers | [InvokeFunctionRequest.HeadersEntry](#paas-function-v1-InvokeFunctionRequest-HeadersEntry) | repeated |  |
| body | [bytes](#bytes) |  |  |






<a name="paas-function-v1-InvokeFunctionRequest-HeadersEntry"></a>

### InvokeFunctionRequest.HeadersEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-function-v1-InvokeFunctionResponse"></a>

### InvokeFunctionResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| status_code | [int32](#int32) |  |  |
| headers | [InvokeFunctionResponse.HeadersEntry](#paas-function-v1-InvokeFunctionResponse-HeadersEntry) | repeated |  |
| body | [bytes](#bytes) |  |  |
| truncated | [bool](#bool) |  | The body was truncated at the limit (1 MiB). |
| duration_ms | [int64](#int64) |  |  |






<a name="paas-function-v1-InvokeFunctionResponse-HeadersEntry"></a>

### InvokeFunctionResponse.HeadersEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-function-v1-ListFunctionVersionsRequest"></a>

### ListFunctionVersionsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| function_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-function-v1-ListFunctionVersionsResponse"></a>

### ListFunctionVersionsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| versions | [FunctionVersion](#paas-function-v1-FunctionVersion) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-function-v1-ListFunctionsRequest"></a>

### ListFunctionsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |
| name | [string](#string) |  |  |






<a name="paas-function-v1-ListFunctionsResponse"></a>

### ListFunctionsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| functions | [Function](#paas-function-v1-Function) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-function-v1-UpdateFunctionRequest"></a>

### UpdateFunctionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| function_id | [string](#string) |  |  |
| resource | [Function](#paas-function-v1-Function) |  |  |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |





 


<a name="paas-function-v1-FunctionAuth"></a>

### FunctionAuth
FunctionAuth is who may call the public endpoint (ADR-0111). Unspecified means IAM.

| Name | Number | Description |
| ---- | ------ | ----------- |
| FUNCTION_AUTH_UNSPECIFIED | 0 |  |
| FUNCTION_AUTH_IAM | 1 |  |
| FUNCTION_AUTH_PUBLIC | 2 |  |



<a name="paas-function-v1-FunctionTriggerType"></a>

### FunctionTriggerType


| Name | Number | Description |
| ---- | ------ | ----------- |
| FUNCTION_TRIGGER_TYPE_UNSPECIFIED | 0 |  |
| FUNCTION_TRIGGER_TYPE_PUBSUB | 1 |  |


 

 


<a name="paas-function-v1-FunctionService"></a>

### FunctionService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateFunction | [CreateFunctionRequest](#paas-function-v1-CreateFunctionRequest) | [Function](#paas-function-v1-Function) |  |
| GetFunction | [GetFunctionRequest](#paas-function-v1-GetFunctionRequest) | [Function](#paas-function-v1-Function) |  |
| ListFunctions | [ListFunctionsRequest](#paas-function-v1-ListFunctionsRequest) | [ListFunctionsResponse](#paas-function-v1-ListFunctionsResponse) |  |
| UpdateFunction | [UpdateFunctionRequest](#paas-function-v1-UpdateFunctionRequest) | [Function](#paas-function-v1-Function) |  |
| DeleteFunction | [DeleteFunctionRequest](#paas-function-v1-DeleteFunctionRequest) | [DeleteFunctionResponse](#paas-function-v1-DeleteFunctionResponse) |  |
| CreateFunctionVersion | [CreateFunctionVersionRequest](#paas-function-v1-CreateFunctionVersionRequest) | [FunctionVersion](#paas-function-v1-FunctionVersion) |  |
| GetFunctionVersion | [GetFunctionVersionRequest](#paas-function-v1-GetFunctionVersionRequest) | [FunctionVersion](#paas-function-v1-FunctionVersion) |  |
| ListFunctionVersions | [ListFunctionVersionsRequest](#paas-function-v1-ListFunctionVersionsRequest) | [ListFunctionVersionsResponse](#paas-function-v1-ListFunctionVersionsResponse) |  |
| ActivateFunctionVersion | [ActivateFunctionVersionRequest](#paas-function-v1-ActivateFunctionVersionRequest) | [Function](#paas-function-v1-Function) |  |
| DeployFunction | [DeployFunctionRequest](#paas-function-v1-DeployFunctionRequest) | [DeployFunctionResponse](#paas-function-v1-DeployFunctionResponse) |  |
| GetFunctionSource | [GetFunctionSourceRequest](#paas-function-v1-GetFunctionSourceRequest) | [GetFunctionSourceResponse](#paas-function-v1-GetFunctionSourceResponse) |  |
| InvokeFunction | [InvokeFunctionRequest](#paas-function-v1-InvokeFunctionRequest) | [InvokeFunctionResponse](#paas-function-v1-InvokeFunctionResponse) | For Web Console trial runs and the MCP tool (ADR-0113, addendum of 2026-12-14). |

 



<a name="paas_iam_v1_common-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/iam/v1/common.proto



<a name="paas-iam-v1-AccessRequest"></a>

### AccessRequest
iam-service-design.md section 10.5. The requester is always a User in Phase 1, but the same
representation as the Principal of role_bindings is reused (for the same reason that
project_access_requests.requester_principal_type is generalized for future extension).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| access_request_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| requester | [Principal](#paas-iam-v1-Principal) |  |  |
| requested_role_id | [string](#string) |  |  |
| status | [AccessRequestStatus](#paas-iam-v1-AccessRequestStatus) |  |  |
| reason | [string](#string) |  |  |
| decided_by | [string](#string) |  | Empty if undecided |
| decide_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Unset if undecided |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-iam-v1-Group"></a>

### Group



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| group_id | [string](#string) |  |  |
| project_id | [string](#string) |  | Owner project |
| name | [string](#string) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-iam-v1-Principal"></a>

### Principal



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| principal_type | [PrincipalType](#paas-iam-v1-PrincipalType) |  |  |
| principal_id | [string](#string) |  |  |






<a name="paas-iam-v1-Role"></a>

### Role
permission_bitmask/bit_index are IAM&#39;s internal representation and are not exposed outside.
Permissions are always expressed as permission_key (string).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| role_id | [string](#string) |  |  |
| type | [RoleType](#paas-iam-v1-RoleType) |  |  |
| project_id | [string](#string) |  | Non-empty only for custom |
| name | [string](#string) |  |  |
| permission_keys | [string](#string) | repeated |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| etag | [string](#string) |  | Opaque string. Required in resource.etag of UpdateCustomRole, which fails with ABORTED if a changeable field has changed since it was read. |
| labels | [Role.LabelsEntry](#paas-iam-v1-Role-LabelsEntry) | repeated | Set on custom roles only: the reserved key &#34;paas.dev/managed-by&#34; (ADR-0180). |






<a name="paas-iam-v1-Role-LabelsEntry"></a>

### Role.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-iam-v1-RoleBinding"></a>

### RoleBinding



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| role_binding_id | [string](#string) |  |  |
| project_id | [string](#string) |  | Scope of the binding |
| principal | [Principal](#paas-iam-v1-Principal) |  |  |
| role_id | [string](#string) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| system_managed | [bool](#bool) |  | A binding for a trusted system service&#39;s ServiceAccount, or for a service group (ADR-0098). It is granted by the system, and tenants cannot delete it (DeleteRoleBinding rejects it). |






<a name="paas-iam-v1-ServiceAccount"></a>

### ServiceAccount



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_account_id | [string](#string) |  |  |
| project_id | [string](#string) |  | Owner project |
| name | [string](#string) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| labels | [ServiceAccount.LabelsEntry](#paas-iam-v1-ServiceAccount-LabelsEntry) | repeated | Only the reserved key &#34;paas.dev/managed-by&#34; (ADR-0130 decision 16, ADR-0180). |






<a name="paas-iam-v1-ServiceAccount-LabelsEntry"></a>

### ServiceAccount.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-iam-v1-User"></a>

### User



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| user_id | [string](#string) |  |  |
| email | [string](#string) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| deactivate_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Time of deactivation (ADR-0139). Unset for an active user. |





 


<a name="paas-iam-v1-AccessRequestStatus"></a>

### AccessRequestStatus


| Name | Number | Description |
| ---- | ------ | ----------- |
| ACCESS_REQUEST_STATUS_UNSPECIFIED | 0 |  |
| ACCESS_REQUEST_STATUS_PENDING | 1 |  |
| ACCESS_REQUEST_STATUS_APPROVED | 2 |  |
| ACCESS_REQUEST_STATUS_REJECTED | 3 |  |
| ACCESS_REQUEST_STATUS_WITHDRAWN | 4 | Withdrawal by the requester (ADR-0023). A state distinct from REJECTED by an approver. |



<a name="paas-iam-v1-PrincipalType"></a>

### PrincipalType


| Name | Number | Description |
| ---- | ------ | ----------- |
| PRINCIPAL_TYPE_UNSPECIFIED | 0 |  |
| PRINCIPAL_TYPE_USER | 1 |  |
| PRINCIPAL_TYPE_SERVICE_ACCOUNT | 2 |  |
| PRINCIPAL_TYPE_GROUP | 3 |  |
| PRINCIPAL_TYPE_PROJECT_AGENT | 4 | Principal without credentials, derived by IAM from a verified Pod SA token (ADR-0132). principal_id is `project-agent:&lt;project_id&gt;`. |



<a name="paas-iam-v1-RoleType"></a>

### RoleType


| Name | Number | Description |
| ---- | ------ | ----------- |
| ROLE_TYPE_UNSPECIFIED | 0 |  |
| ROLE_TYPE_BASIC | 1 |  |
| ROLE_TYPE_PREDEFINED | 2 |  |
| ROLE_TYPE_CUSTOM | 3 |  |


 

 

 



<a name="paas_iam_v1_iam_admin-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/iam/v1/iam_admin.proto



<a name="paas-iam-v1-AddGroupMemberRequest"></a>

### AddGroupMemberRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| group_id | [string](#string) |  |  |
| member | [Principal](#paas-iam-v1-Principal) |  | member_type is one of user/service_account/group |






<a name="paas-iam-v1-AddGroupMemberResponse"></a>

### AddGroupMemberResponse







<a name="paas-iam-v1-ApproveAccessRequestRequest"></a>

### ApproveAccessRequestRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| access_request_id | [string](#string) |  |  |






<a name="paas-iam-v1-CreateCustomRoleRequest"></a>

### CreateCustomRoleRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| permission_keys | [string](#string) | repeated |  |
| labels | [CreateCustomRoleRequest.LabelsEntry](#paas-iam-v1-CreateCustomRoleRequest-LabelsEntry) | repeated |  |






<a name="paas-iam-v1-CreateCustomRoleRequest-LabelsEntry"></a>

### CreateCustomRoleRequest.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-iam-v1-CreateGroupRequest"></a>

### CreateGroupRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| name | [string](#string) |  |  |






<a name="paas-iam-v1-CreateRoleBindingRequest"></a>

### CreateRoleBindingRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| principal | [Principal](#paas-iam-v1-Principal) |  |  |
| role_id | [string](#string) |  |  |






<a name="paas-iam-v1-CreateServiceAccountRequest"></a>

### CreateServiceAccountRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| skip_client_credentials | [bool](#bool) |  | If true, no Hydra client_credentials client (static client_id/secret) is issued, and only the ServiceAccount is created. For workloads that authenticate only with Workload Identity (WorkloadIdentityBinding) (ADR-0063 Decision 4). If omitted (false), one is issued as before. |
| labels | [CreateServiceAccountRequest.LabelsEntry](#paas-iam-v1-CreateServiceAccountRequest-LabelsEntry) | repeated |  |






<a name="paas-iam-v1-CreateServiceAccountRequest-LabelsEntry"></a>

### CreateServiceAccountRequest.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-iam-v1-CreateServiceAccountResponse"></a>

### CreateServiceAccountResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_account | [ServiceAccount](#paas-iam-v1-ServiceAccount) |  |  |
| client_id | [string](#string) |  | Hydra OAuth2 Client ID. Empty with skip_client_credentials |
| client_secret | [string](#string) |  | Returned only on creation and not kept afterwards. Empty with skip_client_credentials |






<a name="paas-iam-v1-CreateWorkloadIdentityBindingRequest"></a>

### CreateWorkloadIdentityBindingRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| service_account_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |
| function_id | [string](#string) |  |  |
| job_id | [string](#string) |  |  |






<a name="paas-iam-v1-DeleteCustomRoleRequest"></a>

### DeleteCustomRoleRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| role_id | [string](#string) |  |  |






<a name="paas-iam-v1-DeleteCustomRoleResponse"></a>

### DeleteCustomRoleResponse







<a name="paas-iam-v1-DeleteGroupRequest"></a>

### DeleteGroupRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| group_id | [string](#string) |  |  |






<a name="paas-iam-v1-DeleteGroupResponse"></a>

### DeleteGroupResponse







<a name="paas-iam-v1-DeleteMcpClientRequest"></a>

### DeleteMcpClientRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| client_id | [string](#string) |  |  |






<a name="paas-iam-v1-DeleteMcpClientResponse"></a>

### DeleteMcpClientResponse







<a name="paas-iam-v1-DeleteRoleBindingRequest"></a>

### DeleteRoleBindingRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| role_binding_id | [string](#string) |  |  |






<a name="paas-iam-v1-DeleteRoleBindingResponse"></a>

### DeleteRoleBindingResponse







<a name="paas-iam-v1-DeleteServiceAccountRequest"></a>

### DeleteServiceAccountRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_account_id | [string](#string) |  |  |






<a name="paas-iam-v1-DeleteServiceAccountResponse"></a>

### DeleteServiceAccountResponse







<a name="paas-iam-v1-DeleteWorkloadIdentityBindingRequest"></a>

### DeleteWorkloadIdentityBindingRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| workload_identity_binding_id | [string](#string) |  |  |






<a name="paas-iam-v1-DeleteWorkloadIdentityBindingResponse"></a>

### DeleteWorkloadIdentityBindingResponse







<a name="paas-iam-v1-GetCurrentUserRequest"></a>

### GetCurrentUserRequest







<a name="paas-iam-v1-GetGroupRequest"></a>

### GetGroupRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| group_id | [string](#string) |  |  |






<a name="paas-iam-v1-GetRoleRequest"></a>

### GetRoleRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| role_id | [string](#string) |  |  |






<a name="paas-iam-v1-GetServiceAccountRequest"></a>

### GetServiceAccountRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_account_id | [string](#string) |  |  |






<a name="paas-iam-v1-ListAccessRequestsRequest"></a>

### ListAccessRequestsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListAccessRequestsResponse"></a>

### ListAccessRequestsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| access_requests | [AccessRequest](#paas-iam-v1-AccessRequest) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListGroupMembersRequest"></a>

### ListGroupMembersRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| group_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListGroupMembersResponse"></a>

### ListGroupMembersResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| members | [Principal](#paas-iam-v1-Principal) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListGroupsRequest"></a>

### ListGroupsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListGroupsResponse"></a>

### ListGroupsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| groups | [Group](#paas-iam-v1-Group) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListMcpClientsRequest"></a>

### ListMcpClientsRequest







<a name="paas-iam-v1-ListMcpClientsResponse"></a>

### ListMcpClientsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| mcp_clients | [McpClient](#paas-iam-v1-McpClient) | repeated |  |






<a name="paas-iam-v1-ListPermissionsRequest"></a>

### ListPermissionsRequest







<a name="paas-iam-v1-ListPermissionsResponse"></a>

### ListPermissionsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| permissions | [Permission](#paas-iam-v1-Permission) | repeated |  |






<a name="paas-iam-v1-ListRoleBindingsRequest"></a>

### ListRoleBindingsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListRoleBindingsResponse"></a>

### ListRoleBindingsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| role_bindings | [RoleBinding](#paas-iam-v1-RoleBinding) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListRolesRequest"></a>

### ListRolesRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  | If project_id is given, returns all basic/predefined/custom roles of that Project. If not, returns only the global basic/predefined roles. |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListRolesResponse"></a>

### ListRolesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| roles | [Role](#paas-iam-v1-Role) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListServiceAccountPermissionsRequest"></a>

### ListServiceAccountPermissionsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| service_account_id | [string](#string) |  |  |






<a name="paas-iam-v1-ListServiceAccountPermissionsResponse"></a>

### ListServiceAccountPermissionsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| permission_keys | [string](#string) | repeated |  |
| service_disabled_permission_keys | [string](#string) | repeated | Held, but unusable until their OPT_IN service is enabled in the Project. |
| delegation_refusal | [string](#string) |  | If non-empty, the caller can neither bind a workload to this ServiceAccount nor reissue its key (this is the reason). A value for checking in advance; it changes nothing. |






<a name="paas-iam-v1-ListServiceAccountsRequest"></a>

### ListServiceAccountsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListServiceAccountsResponse"></a>

### ListServiceAccountsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_accounts | [ServiceAccount](#paas-iam-v1-ServiceAccount) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListUsersRequest"></a>

### ListUsersRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| organization_id | [string](#string) |  | Required. ID of an Organization of which the caller is a member. |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListUsersResponse"></a>

### ListUsersResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| users | [User](#paas-iam-v1-User) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListWorkloadIdentityBindingsRequest"></a>

### ListWorkloadIdentityBindingsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| service_account_id | [string](#string) |  |  |






<a name="paas-iam-v1-ListWorkloadIdentityBindingsResponse"></a>

### ListWorkloadIdentityBindingsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| bindings | [WorkloadIdentityBinding](#paas-iam-v1-WorkloadIdentityBinding) | repeated |  |






<a name="paas-iam-v1-McpClient"></a>

### McpClient
McpClient is an OAuth client an MCP host registered and the user consented to.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| client_id | [string](#string) |  |  |
| name | [string](#string) |  | The name the program gave itself; nobody has checked it. |
| consent_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| last_use_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Unset until a token is issued after consent. Updated at most hourly. |






<a name="paas-iam-v1-Permission"></a>

### Permission



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service | [string](#string) |  |  |
| permission_key | [string](#string) |  |  |






<a name="paas-iam-v1-RejectAccessRequestRequest"></a>

### RejectAccessRequestRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| access_request_id | [string](#string) |  |  |






<a name="paas-iam-v1-RemoveGroupMemberRequest"></a>

### RemoveGroupMemberRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| group_id | [string](#string) |  |  |
| member | [Principal](#paas-iam-v1-Principal) |  |  |






<a name="paas-iam-v1-RemoveGroupMemberResponse"></a>

### RemoveGroupMemberResponse







<a name="paas-iam-v1-RotateServiceAccountKeyRequest"></a>

### RotateServiceAccountKeyRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_account_id | [string](#string) |  |  |






<a name="paas-iam-v1-RotateServiceAccountKeyResponse"></a>

### RotateServiceAccountKeyResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| client_id | [string](#string) |  |  |
| client_secret | [string](#string) |  | New secret. Returned only in this response |






<a name="paas-iam-v1-UpdateCustomRoleRequest"></a>

### UpdateCustomRoleRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| role_id | [string](#string) |  |  |
| resource | [Role](#paas-iam-v1-Role) |  |  |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |






<a name="paas-iam-v1-WorkloadIdentityBinding"></a>

### WorkloadIdentityBinding



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| workload_identity_binding_id | [string](#string) |  |  |
| service_account_id | [string](#string) |  |  |
| subject | [string](#string) |  | Subject of the bound K8s ServiceAccount. IAM assembles it from the environment_id and application_id specified by the caller. |





 

 

 


<a name="paas-iam-v1-IamAdminService"></a>

### IamAdminService
IamAdminService provides management of User/ServiceAccount/Group/Role/RoleBinding and
registration into the permission catalog. A low-frequency, write-centric management API.
High-frequency authorization checks are handled by IamAuthzService (iam_authz.proto), a
separate process and service definition.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| GetCurrentUser | [GetCurrentUserRequest](#paas-iam-v1-GetCurrentUserRequest) | [User](#paas-iam-v1-User) | --- User --- |
| ListUsers | [ListUsersRequest](#paas-iam-v1-ListUsersRequest) | [ListUsersResponse](#paas-iam-v1-ListUsersResponse) | Returns only Users who are members of the given Organization (the caller must also be a member). Users outside the organization cannot be retrieved. Searching all users is done by IamPlatformAdminService.ListAllUsers for Operators. |
| ListMcpClients | [ListMcpClientsRequest](#paas-iam-v1-ListMcpClientsRequest) | [ListMcpClientsResponse](#paas-iam-v1-ListMcpClientsResponse) | --- MCP client (ADR-0165) --- The MCP clients the caller has consented to. Neither RPC is an MCP tool, so an agent cannot list or remove the other clients of the user it acts for. |
| DeleteMcpClient | [DeleteMcpClientRequest](#paas-iam-v1-DeleteMcpClientRequest) | [DeleteMcpClientResponse](#paas-iam-v1-DeleteMcpClientResponse) | Stops one of the caller&#39;s agents (ADR-0169): removes the client with its grants and refresh tokens, refuses the access tokens already issued to it within seconds, and closes the Tasks it created, which deletes what they own. |
| CreateServiceAccount | [CreateServiceAccountRequest](#paas-iam-v1-CreateServiceAccountRequest) | [CreateServiceAccountResponse](#paas-iam-v1-CreateServiceAccountResponse) | --- ServiceAccount --- |
| GetServiceAccount | [GetServiceAccountRequest](#paas-iam-v1-GetServiceAccountRequest) | [ServiceAccount](#paas-iam-v1-ServiceAccount) |  |
| ListServiceAccounts | [ListServiceAccountsRequest](#paas-iam-v1-ListServiceAccountsRequest) | [ListServiceAccountsResponse](#paas-iam-v1-ListServiceAccountsResponse) |  |
| DeleteServiceAccount | [DeleteServiceAccountRequest](#paas-iam-v1-DeleteServiceAccountRequest) | [DeleteServiceAccountResponse](#paas-iam-v1-DeleteServiceAccountResponse) |  |
| RotateServiceAccountKey | [RotateServiceAccountKeyRequest](#paas-iam-v1-RotateServiceAccountKeyRequest) | [RotateServiceAccountKeyResponse](#paas-iam-v1-RotateServiceAccountKeyResponse) | Regenerates the client_secret on the Hydra side. The ServiceAccount itself is not recreated. Deliberately not an MCP tool: the new client_secret is a long-lived credential that keeps working after the agent&#39;s MCP client is removed. |
| CreateWorkloadIdentityBinding | [CreateWorkloadIdentityBindingRequest](#paas-iam-v1-CreateWorkloadIdentityBindingRequest) | [WorkloadIdentityBinding](#paas-iam-v1-WorkloadIdentityBinding) | --- WorkloadIdentityBinding (ADR-0063) --- A binding that lets the K8s ServiceAccount of a deployed Application act as a ServiceAccount of the Project. It has no role; permissions are given through ordinary RoleBindings to the bound ServiceAccount. Deliberately not an MCP tool: it lets a workload act as a ServiceAccount, and what is granted stays after the agent&#39;s MCP client is removed (ADR-0034). |
| ListWorkloadIdentityBindings | [ListWorkloadIdentityBindingsRequest](#paas-iam-v1-ListWorkloadIdentityBindingsRequest) | [ListWorkloadIdentityBindingsResponse](#paas-iam-v1-ListWorkloadIdentityBindingsResponse) |  |
| DeleteWorkloadIdentityBinding | [DeleteWorkloadIdentityBindingRequest](#paas-iam-v1-DeleteWorkloadIdentityBindingRequest) | [DeleteWorkloadIdentityBindingResponse](#paas-iam-v1-DeleteWorkloadIdentityBindingResponse) |  |
| CreateGroup | [CreateGroupRequest](#paas-iam-v1-CreateGroupRequest) | [Group](#paas-iam-v1-Group) | --- Group --- |
| GetGroup | [GetGroupRequest](#paas-iam-v1-GetGroupRequest) | [Group](#paas-iam-v1-Group) |  |
| ListGroups | [ListGroupsRequest](#paas-iam-v1-ListGroupsRequest) | [ListGroupsResponse](#paas-iam-v1-ListGroupsResponse) |  |
| DeleteGroup | [DeleteGroupRequest](#paas-iam-v1-DeleteGroupRequest) | [DeleteGroupResponse](#paas-iam-v1-DeleteGroupResponse) |  |
| AddGroupMember | [AddGroupMemberRequest](#paas-iam-v1-AddGroupMemberRequest) | [AddGroupMemberResponse](#paas-iam-v1-AddGroupMemberResponse) | Deliberately not an MCP tool: a member gets every role of the group, and what is granted stays after the agent&#39;s MCP client is removed (ADR-0034). |
| RemoveGroupMember | [RemoveGroupMemberRequest](#paas-iam-v1-RemoveGroupMemberRequest) | [RemoveGroupMemberResponse](#paas-iam-v1-RemoveGroupMemberResponse) |  |
| ListGroupMembers | [ListGroupMembersRequest](#paas-iam-v1-ListGroupMembersRequest) | [ListGroupMembersResponse](#paas-iam-v1-ListGroupMembersResponse) |  |
| CreateCustomRole | [CreateCustomRoleRequest](#paas-iam-v1-CreateCustomRoleRequest) | [Role](#paas-iam-v1-Role) | --- Role --- basic/predefined roles are read-only (Create/Update/Delete apply to custom roles only). |
| UpdateCustomRole | [UpdateCustomRoleRequest](#paas-iam-v1-UpdateCustomRoleRequest) | [Role](#paas-iam-v1-Role) | Deliberately not an MCP tool: it changes what everyone bound to the role may do, and what is granted stays after the agent&#39;s MCP client is removed (ADR-0034). |
| DeleteCustomRole | [DeleteCustomRoleRequest](#paas-iam-v1-DeleteCustomRoleRequest) | [DeleteCustomRoleResponse](#paas-iam-v1-DeleteCustomRoleResponse) |  |
| GetRole | [GetRoleRequest](#paas-iam-v1-GetRoleRequest) | [Role](#paas-iam-v1-Role) |  |
| ListRoles | [ListRolesRequest](#paas-iam-v1-ListRolesRequest) | [ListRolesResponse](#paas-iam-v1-ListRolesResponse) |  |
| CreateRoleBinding | [CreateRoleBindingRequest](#paas-iam-v1-CreateRoleBindingRequest) | [RoleBinding](#paas-iam-v1-RoleBinding) | --- RoleBinding --- Deliberately not an MCP tool: it grants access, and what is granted stays after the agent&#39;s MCP client is removed (ADR-0034). |
| DeleteRoleBinding | [DeleteRoleBindingRequest](#paas-iam-v1-DeleteRoleBindingRequest) | [DeleteRoleBindingResponse](#paas-iam-v1-DeleteRoleBindingResponse) |  |
| ListRoleBindings | [ListRoleBindingsRequest](#paas-iam-v1-ListRoleBindingsRequest) | [ListRoleBindingsResponse](#paas-iam-v1-ListRoleBindingsResponse) |  |
| ListServiceAccountPermissions | [ListServiceAccountPermissionsRequest](#paas-iam-v1-ListServiceAccountPermissionsRequest) | [ListServiceAccountPermissionsResponse](#paas-iam-v1-ListServiceAccountPermissionsResponse) | What a ServiceAccount may do in a Project, through its own RoleBindings and its Groups&#39; (ADR-0180). Service accounts only: a user cannot be asked about. |
| ListPermissions | [ListPermissionsRequest](#paas-iam-v1-ListPermissionsRequest) | [ListPermissionsResponse](#paas-iam-v1-ListPermissionsResponse) | --- Permission catalog (read-only) --- RegisterPermission/RegisterPredefinedRole (changes to the catalog itself) have been moved to IamPlatformAdminService (iam_platform_admin.proto, ADR-0022). Returns all registered permissions (used by the custom role create/edit screen of /iam/roles to build a searchable picker grouped by the registering service, web-console-design.md chapter 8). There is no paging (YAGNI: unlike bit_index, permissions rows are not a main DB access path; the whole catalog is simply read each time, so adding a stable paging cursor to the repo layer is not worth the cost. The assumption is that fetching a few hundred entries at once is sufficient). |
| ListAccessRequests | [ListAccessRequestsRequest](#paas-iam-v1-ListAccessRequestsRequest) | [ListAccessRequestsResponse](#paas-iam-v1-ListAccessRequestsResponse) | --- Access Request (requests and approvals for Platform Operators to access a Tenant Project, iam-service-design.md section 10.5) --- Unlike the principal of CreateRoleBinding, the requester is fixed to the calling Principal (derived from the ForwardAuth header). For the same reason as GetCurrentUser (web-console-design.md chapter 9), a request cannot be made on behalf of another Principal. CreateAccessRequest moved to IamPlatformAdminService (ADR-0023): its only real caller is Operator Console, which must never depend on this service&#39;s public &#34;web&#34; entryPoint. |
| ApproveAccessRequest | [ApproveAccessRequestRequest](#paas-iam-v1-ApproveAccessRequestRequest) | [AccessRequest](#paas-iam-v1-AccessRequest) | Approval internally calls the processing equivalent to the existing CreateRoleBinding (including L2 cache invalidation). decided_by is also fixed to the calling Principal. Deliberately not an MCP tool: approving creates a RoleBinding, and what is granted stays after the agent&#39;s MCP client is removed (ADR-0034). |
| RejectAccessRequest | [RejectAccessRequestRequest](#paas-iam-v1-RejectAccessRequestRequest) | [AccessRequest](#paas-iam-v1-AccessRequest) |  |

 



<a name="paas_iam_v1_iam_authz-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/iam/v1/iam_authz.proto



<a name="paas-iam-v1-CheckPermissionForPrincipalsRequest"></a>

### CheckPermissionForPrincipalsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| principals | [Principal](#paas-iam-v1-Principal) | repeated |  |
| permission_key | [string](#string) |  |  |






<a name="paas-iam-v1-CheckPermissionForPrincipalsResponse"></a>

### CheckPermissionForPrincipalsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| allowed | [CheckPermissionForPrincipalsResponse.AllowedEntry](#paas-iam-v1-CheckPermissionForPrincipalsResponse-AllowedEntry) | repeated | principal_id -&gt; whether allowed |






<a name="paas-iam-v1-CheckPermissionForPrincipalsResponse-AllowedEntry"></a>

### CheckPermissionForPrincipalsResponse.AllowedEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [bool](#bool) |  |  |






<a name="paas-iam-v1-CheckPermissionRequest"></a>

### CheckPermissionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| principal | [Principal](#paas-iam-v1-Principal) |  |  |
| permission_key | [string](#string) |  |  |
| client_id | [string](#string) |  | The MCP client acting for principal, set only when the caller&#39;s token is an MCP client&#39;s. A client its User removed is denied (ADR-0169). |






<a name="paas-iam-v1-CheckPermissionResponse"></a>

### CheckPermissionResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| allowed | [bool](#bool) |  |  |
| deny_reason | [DenyReason](#paas-iam-v1-DenyReason) |  | Reason for denial when allowed=false (ADR-0100). Always UNSPECIFIED when allowed=true. |
| service_id | [string](#string) |  | When deny_reason=SERVICE_NOT_ENABLED, the identifier of the service that must be enabled (the name to pass to EnableService). It is not necessarily the prefix of the permission key (the service of workloadobs.logs.read is workloadobs). Empty otherwise. |






<a name="paas-iam-v1-CheckPermissionsRequest"></a>

### CheckPermissionsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| principal | [Principal](#paas-iam-v1-Principal) |  |  |
| permission_keys | [string](#string) | repeated |  |






<a name="paas-iam-v1-CheckPermissionsResponse"></a>

### CheckPermissionsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| allowed | [CheckPermissionsResponse.AllowedEntry](#paas-iam-v1-CheckPermissionsResponse-AllowedEntry) | repeated | permission_key -&gt; whether allowed |






<a name="paas-iam-v1-CheckPermissionsResponse-AllowedEntry"></a>

### CheckPermissionsResponse.AllowedEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [bool](#bool) |  |  |






<a name="paas-iam-v1-ListEffectivePermissionsRequest"></a>

### ListEffectivePermissionsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| principal | [Principal](#paas-iam-v1-Principal) |  |  |






<a name="paas-iam-v1-ListEffectivePermissionsResponse"></a>

### ListEffectivePermissionsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| permission_keys | [string](#string) | repeated |  |
| service_disabled_permission_keys | [string](#string) | repeated | Keys the principal holds but cannot use until their OPT_IN service is enabled in the Project. |





 


<a name="paas-iam-v1-DenyReason"></a>

### DenyReason
DenyReason is why a single CheckPermission was denied.

| Name | Number | Description |
| ---- | ------ | ----------- |
| DENY_REASON_UNSPECIFIED | 0 |  |
| DENY_REASON_PERMISSION_DENIED | 1 | The principal does not have the permission. |
| DENY_REASON_SERVICE_NOT_ENABLED | 2 | The principal has the permission, but the OPT_IN service the permission belongs to is not enabled for the Project. Not returned to principals without the permission (so that the Project&#39;s enabled services are not leaked). |


 

 


<a name="paas-iam-v1-IamAuthzService"></a>

### IamAuthzService
IamAuthzService is a thin gRPC service that provides only authorization checks.
It is a hot path called at high frequency from the gRPC interceptors of all services, so it is
deployed as a process separate from IamAdminService and scaled independently (see
iam-service-design.md chapter 2 for details).

Only permission_key (string) is exchanged, and IAM&#39;s internal bitmask/bit_index representation is
never exposed outside. Callers do not need to know this internal representation.

This interface has two implementations (iam-service-design.md chapter 6):
  - IAM Authz itself (Redis cache &#43; Postgres fallback; gRPC over the cluster network)
  - IAM Authz Node Agent (a DaemonSet on each K8s node; holds a node-local in-memory cache and is
    called by workload Pods over a Unix Domain Socket. On a miss it forwards to IAM Authz itself)
The caller (pkg/authz) does not distinguish which implementation it is.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CheckPermission | [CheckPermissionRequest](#paas-iam-v1-CheckPermissionRequest) | [CheckPermissionResponse](#paas-iam-v1-CheckPermissionResponse) |  |
| CheckPermissions | [CheckPermissionsRequest](#paas-iam-v1-CheckPermissionsRequest) | [CheckPermissionsResponse](#paas-iam-v1-CheckPermissionsResponse) | Checks multiple permission_keys in one RPC (for batching with the same project_id/principal). |
| CheckPermissionForPrincipals | [CheckPermissionForPrincipalsRequest](#paas-iam-v1-CheckPermissionForPrincipalsRequest) | [CheckPermissionForPrincipalsResponse](#paas-iam-v1-CheckPermissionForPrincipalsResponse) | A batch along the opposite axis to CheckPermissions: checks multiple principals at once for the same project_id/permission_key (for hot paths that query one permission_key for many candidate principals, such as the PROJECT scope fan-out of notification-worker. Load measurement on 2026-09-26 confirmed that calling CheckPermission per candidate was N&#43;1). |
| ListEffectivePermissions | [ListEffectivePermissionsRequest](#paas-iam-v1-ListEffectivePermissionsRequest) | [ListEffectivePermissionsResponse](#paas-iam-v1-ListEffectivePermissionsResponse) | Returns all permission_keys the principal effectively has in that Project (for display in admin UIs). |

 



<a name="paas_iam_v1_iam_workload_identity-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/iam/v1/iam_workload_identity.proto



<a name="paas-iam-v1-ExchangeWorkloadIdentityTokenRequest"></a>

### ExchangeWorkloadIdentityTokenRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| projected_token | [string](#string) |  | Projected ServiceAccountToken (JWT) mounted in the Pod. |






<a name="paas-iam-v1-ExchangeWorkloadIdentityTokenResponse"></a>

### ExchangeWorkloadIdentityTokenResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| access_token | [string](#string) |  |  |
| expires_in_seconds | [int64](#int64) |  |  |





 

 

 


<a name="paas-iam-v1-IamWorkloadIdentityService"></a>

### IamWorkloadIdentityService
IamWorkloadIdentityService is the service through which tenant workloads exchange a K8s
projected ServiceAccountToken for a Minerva platform access token
(ADR-0063, ADR-0067). The caller has no Bearer token, and the projected token in the request is
itself the credential, so it is exposed on a dedicated route that does not go through Traefik&#39;s
authentication middleware.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ExchangeWorkloadIdentityToken | [ExchangeWorkloadIdentityTokenRequest](#paas-iam-v1-ExchangeWorkloadIdentityTokenRequest) | [ExchangeWorkloadIdentityTokenResponse](#paas-iam-v1-ExchangeWorkloadIdentityTokenResponse) | Verifies the projected token, obtains from Hydra (RFC 7523 JWT Bearer grant) an access token as the ServiceAccount bound by the corresponding WorkloadIdentityBinding, and returns it. IAM does not sign anything itself.

An invalid token, a missing binding and an audience mismatch return an indistinguishable UNAUTHENTICATED, so that the existence of a binding cannot be probed. Upstream failures such as Hydra are UNAVAILABLE, distinct from authentication failure. |

 



<a name="paas_kv_v1_kv-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/kv/v1/kv.proto



<a name="paas-kv-v1-ConnectionInfo"></a>

### ConnectionInfo
ConnectionInfo never holds the password. It is reachable only from inside the Environment.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| host | [string](#string) |  |  |
| port | [int32](#int32) |  |  |
| user | [string](#string) |  |  |
| ca_cert | [string](#string) |  | ca_cert is the PEM CA that signs the server certificate; clients verify it. |
| uri | [string](#string) |  | uri is rediss://user@host:port, with no password. |






<a name="paas-kv-v1-CreateKVStoreRequest"></a>

### CreateKVStoreRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| name | [string](#string) |  | name is unique within the Environment: a DNS-1035 label of at most 40 characters. Cannot be changed later. |
| display_name | [string](#string) |  | display_name is for people; 1-128 characters. Defaults to name when empty. |
| plan | [KVPlan](#paas-kv-v1-KVPlan) |  |  |
| eviction_policy | [KVEvictionPolicy](#paas-kv-v1-KVEvictionPolicy) |  | eviction_policy defaults to allkeys-lru when unspecified. |
| labels | [CreateKVStoreRequest.LabelsEntry](#paas-kv-v1-CreateKVStoreRequest-LabelsEntry) | repeated |  |






<a name="paas-kv-v1-CreateKVStoreRequest-LabelsEntry"></a>

### CreateKVStoreRequest.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-kv-v1-DeleteKVStoreRequest"></a>

### DeleteKVStoreRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| kv_store_id | [string](#string) |  |  |






<a name="paas-kv-v1-DeleteKVStoreResponse"></a>

### DeleteKVStoreResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| referencing_config_revisions | [string](#string) | repeated | referencing_config_revisions are the ConfigRevisions (names) whose kv_refs point at the deleted KVStore; Pods that pin them lose their connection. The delete is not refused. |






<a name="paas-kv-v1-GetConnectionInfoRequest"></a>

### GetConnectionInfoRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| kv_store_id | [string](#string) |  |  |






<a name="paas-kv-v1-GetKVStoreRequest"></a>

### GetKVStoreRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| kv_store_id | [string](#string) |  |  |






<a name="paas-kv-v1-KVCredentials"></a>

### KVCredentials
KVCredentials holds the plaintext password. Never log or store it.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| user | [string](#string) |  |  |
| password | [string](#string) |  |  |
| uri | [string](#string) |  | uri embeds the password. |






<a name="paas-kv-v1-KVEndpoint"></a>

### KVEndpoint



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| host | [string](#string) |  |  |
| port | [int32](#int32) |  |  |






<a name="paas-kv-v1-KVStatus"></a>

### KVStatus



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| phase | [paas.common.v1.ResourcePhase](#paas-common-v1-ResourcePhase) |  | PROVISIONING and UPDATING report IN_PROGRESS, READY AVAILABLE, a stopped store STOPPED (ADR-0136); reason says which. |
| reason | [string](#string) |  | reason and message come from the Ready condition: Provisioning, Updating, Stopping, Starting, Stopped, DeploymentFailed or Deleting. |
| message | [string](#string) |  |  |
| endpoint | [KVEndpoint](#paas-kv-v1-KVEndpoint) |  | endpoint is the in-cluster Service; empty until it exists. |






<a name="paas-kv-v1-KVStore"></a>

### KVStore



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| kv_store_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| display_name | [string](#string) |  |  |
| plan | [KVPlan](#paas-kv-v1-KVPlan) |  |  |
| eviction_policy | [KVEvictionPolicy](#paas-kv-v1-KVEvictionPolicy) |  |  |
| suspended | [bool](#bool) |  | suspended is true while the KVStore is (being) stopped. |
| status | [KVStatus](#paas-kv-v1-KVStatus) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| name | [string](#string) |  | Name unique within the Environment (DNS-1035 label, up to 40 characters). It cannot be changed after creation. |
| etag | [string](#string) |  | Opaque version. When passed to UpdateKVStore, it fails with ABORTED if the resource changed since it was read. Required by UpdateKVStore. |
| labels | [KVStore.LabelsEntry](#paas-kv-v1-KVStore-LabelsEntry) | repeated |  |






<a name="paas-kv-v1-KVStore-LabelsEntry"></a>

### KVStore.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-kv-v1-ListKVStoresRequest"></a>

### ListKVStoresRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |
| name | [string](#string) |  | name returns only the KVStore with this name; empty lists all. |






<a name="paas-kv-v1-ListKVStoresResponse"></a>

### ListKVStoresResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| kv_stores | [KVStore](#paas-kv-v1-KVStore) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-kv-v1-ReadKVCredentialsRequest"></a>

### ReadKVCredentialsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| kv_store_id | [string](#string) |  |  |






<a name="paas-kv-v1-RotateKVCredentialsRequest"></a>

### RotateKVCredentialsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| kv_store_id | [string](#string) |  |  |






<a name="paas-kv-v1-RotateKVCredentialsResponse"></a>

### RotateKVCredentialsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| referencing_config_revisions | [string](#string) | repeated | referencing_config_revisions are the ConfigRevisions (names) that expose this KVStore&#39;s values through kv_refs. A running Pod keeps the password it started with until it restarts, and FunctionVersions stay on the old one until a new version is made. |






<a name="paas-kv-v1-StartKVStoreRequest"></a>

### StartKVStoreRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| kv_store_id | [string](#string) |  |  |






<a name="paas-kv-v1-StopKVStoreRequest"></a>

### StopKVStoreRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| kv_store_id | [string](#string) |  |  |






<a name="paas-kv-v1-UpdateKVStoreRequest"></a>

### UpdateKVStoreRequest
UpdateKVStoreRequest changes the fields named in update_mask, taken from resource. Updatable
paths: display_name, plan, eviction_policy, labels. suspended is changed with StopKVStore/StartKVStore.
name is immutable.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| kv_store_id | [string](#string) |  |  |
| resource | [KVStore](#paas-kv-v1-KVStore) |  |  |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |





 


<a name="paas-kv-v1-KVEvictionPolicy"></a>

### KVEvictionPolicy
KVEvictionPolicy is Valkey&#39;s maxmemory-policy.

| Name | Number | Description |
| ---- | ------ | ----------- |
| KV_EVICTION_POLICY_UNSPECIFIED | 0 |  |
| KV_EVICTION_POLICY_ALLKEYS_LRU | 1 |  |
| KV_EVICTION_POLICY_VOLATILE_LRU | 2 |  |
| KV_EVICTION_POLICY_NOEVICTION | 3 |  |



<a name="paas-kv-v1-KVPlan"></a>

### KVPlan
KVPlan is a fixed maxmemory/CPU/maxclients tuple (kv-service-design.md chapter 4).

| Name | Number | Description |
| ---- | ------ | ----------- |
| KV_PLAN_UNSPECIFIED | 0 |  |
| KV_PLAN_NANO | 1 |  |
| KV_PLAN_SMALL | 2 |  |
| KV_PLAN_MEDIUM | 3 |  |


 

 


<a name="paas-kv-v1-KVService"></a>

### KVService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateKVStore | [CreateKVStoreRequest](#paas-kv-v1-CreateKVStoreRequest) | [KVStore](#paas-kv-v1-KVStore) |  |
| GetKVStore | [GetKVStoreRequest](#paas-kv-v1-GetKVStoreRequest) | [KVStore](#paas-kv-v1-KVStore) |  |
| ListKVStores | [ListKVStoresRequest](#paas-kv-v1-ListKVStoresRequest) | [ListKVStoresResponse](#paas-kv-v1-ListKVStoresResponse) |  |
| UpdateKVStore | [UpdateKVStoreRequest](#paas-kv-v1-UpdateKVStoreRequest) | [KVStore](#paas-kv-v1-KVStore) | UpdateKVStore changes only the fields named in update_mask. |
| DeleteKVStore | [DeleteKVStoreRequest](#paas-kv-v1-DeleteKVStoreRequest) | [DeleteKVStoreResponse](#paas-kv-v1-DeleteKVStoreResponse) |  |
| StopKVStore | [StopKVStoreRequest](#paas-kv-v1-StopKVStoreRequest) | [KVStore](#paas-kv-v1-KVStore) | StopKVStore removes the Pod. With no persistence the store is empty when it is started again. |
| StartKVStore | [StartKVStoreRequest](#paas-kv-v1-StartKVStoreRequest) | [KVStore](#paas-kv-v1-KVStore) |  |
| GetConnectionInfo | [GetConnectionInfoRequest](#paas-kv-v1-GetConnectionInfoRequest) | [ConnectionInfo](#paas-kv-v1-ConnectionInfo) | GetConnectionInfo returns how to reach the KVStore, without the password. |
| ReadKVCredentials | [ReadKVCredentialsRequest](#paas-kv-v1-ReadKVCredentialsRequest) | [KVCredentials](#paas-kv-v1-KVCredentials) | ReadKVCredentials returns the password in plaintext. Every call is audited. |
| RotateKVCredentials | [RotateKVCredentialsRequest](#paas-kv-v1-RotateKVCredentialsRequest) | [RotateKVCredentialsResponse](#paas-kv-v1-RotateKVCredentialsResponse) | RotateKVCredentials replaces the password and restarts the Pod, which EMPTIES the store. |

 



<a name="paas_manifest_v1_manifest-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/manifest/v1/manifest.proto



<a name="paas-manifest-v1-AddTemplateVersionRequest"></a>

### AddTemplateVersionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| template_id | [string](#string) |  |  |
| parameters | [TemplateParameter](#paas-manifest-v1-TemplateParameter) | repeated |  |
| manifest | [string](#string) |  |  |






<a name="paas-manifest-v1-ApplyFinished"></a>

### ApplyFinished



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| converged | [bool](#bool) |  | False when something is left; plan and apply again. |
| message | [string](#string) |  |  |






<a name="paas-manifest-v1-ApplyHeartbeat"></a>

### ApplyHeartbeat
ApplyHeartbeat keeps the stream alive while a resource is being waited for.






<a name="paas-manifest-v1-ApplyManifestRequest"></a>

### ApplyManifestRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment | [string](#string) |  |  |
| manifest | [string](#string) |  |  |
| plan_hash | [string](#string) |  |  |
| template | [TemplateSource](#paas-manifest-v1-TemplateSource) |  |  |






<a name="paas-manifest-v1-ApplyManifestResponse"></a>

### ApplyManifestResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| started | [ApplyStarted](#paas-manifest-v1-ApplyStarted) |  |  |
| heartbeat | [ApplyHeartbeat](#paas-manifest-v1-ApplyHeartbeat) |  |  |
| result | [ResourceResult](#paas-manifest-v1-ResourceResult) |  |  |
| finished | [ApplyFinished](#paas-manifest-v1-ApplyFinished) |  |  |






<a name="paas-manifest-v1-ApplyStarted"></a>

### ApplyStarted
ApplyStarted is sent before the first write.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| total | [int32](#int32) |  |  |






<a name="paas-manifest-v1-CreateTemplateRequest"></a>

### CreateTemplateRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| description | [string](#string) |  |  |
| parameters | [TemplateParameter](#paas-manifest-v1-TemplateParameter) | repeated |  |
| manifest | [string](#string) |  |  |






<a name="paas-manifest-v1-DeleteTemplateRequest"></a>

### DeleteTemplateRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| template_id | [string](#string) |  |  |






<a name="paas-manifest-v1-DeleteTemplateResponse"></a>

### DeleteTemplateResponse







<a name="paas-manifest-v1-GetTemplateRequest"></a>

### GetTemplateRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| template_id | [string](#string) |  |  |
| version | [int32](#int32) |  | 0 is the latest. |






<a name="paas-manifest-v1-GetTemplateResponse"></a>

### GetTemplateResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| template | [Template](#paas-manifest-v1-Template) |  |  |
| version | [TemplateVersion](#paas-manifest-v1-TemplateVersion) |  |  |






<a name="paas-manifest-v1-ListTemplatesRequest"></a>

### ListTemplatesRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-manifest-v1-ListTemplatesResponse"></a>

### ListTemplatesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| templates | [Template](#paas-manifest-v1-Template) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-manifest-v1-MissingSecret"></a>

### MissingSecret
MissingSecret is a Secret version the manifest refers to that does not exist
yet. Add a value to the Secret (creating it first) before applying.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| version | [int32](#int32) |  |  |
| exists | [bool](#bool) |  |  |
| next_version | [int32](#int32) |  | The number the next value added gets. Adding one satisfies the reference only when this equals version. |
| declared | [bool](#bool) |  | Set when the manifest declares the Secret; description is what it declares. |
| description | [string](#string) |  |  |






<a name="paas-manifest-v1-PlanEntry"></a>

### PlanEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| kind | [string](#string) |  |  |
| name | [string](#string) |  |  |
| environment | [string](#string) |  | Empty for a Project-level resource. |
| action | [PlanAction](#paas-manifest-v1-PlanAction) |  |  |
| changed_paths | [string](#string) | repeated |  |
| immutable_paths | [string](#string) | repeated |  |
| release_from | [string](#string) |  | Set when the Application would get a new Release. release_from is empty when it runs none yet. |
| release_to | [string](#string) |  |  |
| warnings | [string](#string) | repeated |  |






<a name="paas-manifest-v1-PlanManifestRequest"></a>

### PlanManifestRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment | [string](#string) |  |  |
| manifest | [string](#string) |  | Exactly one of manifest and template. |
| template | [TemplateSource](#paas-manifest-v1-TemplateSource) |  |  |






<a name="paas-manifest-v1-PlanManifestResponse"></a>

### PlanManifestResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| plan_hash | [string](#string) |  |  |
| entries | [PlanEntry](#paas-manifest-v1-PlanEntry) | repeated |  |
| disabled_services | [string](#string) | repeated | Services the manifest needs that the Project has not enabled. Enable them with EnableService, then plan again. |
| missing_secrets | [MissingSecret](#paas-manifest-v1-MissingSecret) | repeated |  |
| has_changes | [bool](#bool) |  |  |
| expanded_manifest | [string](#string) |  | What the template expanded to, for review. Empty when a manifest was sent. |






<a name="paas-manifest-v1-PublishTemplateRequest"></a>

### PublishTemplateRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| template_id | [string](#string) |  |  |
| version | [int32](#int32) |  | There is no &#34;latest&#34;: the version that was reviewed is the one published. |






<a name="paas-manifest-v1-ResourceResult"></a>

### ResourceResult



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| kind | [string](#string) |  |  |
| name | [string](#string) |  |  |
| environment | [string](#string) |  |  |
| status | [ApplyStatus](#paas-manifest-v1-ApplyStatus) |  |  |
| message | [string](#string) |  |  |






<a name="paas-manifest-v1-Template"></a>

### Template



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| template_id | [string](#string) |  |  |
| project_id | [string](#string) |  | The owning Project. Empty for a common template. |
| name | [string](#string) |  |  |
| description | [string](#string) |  |  |
| latest_version | [int32](#int32) |  | For a template of another Project, the published version. |
| created_by | [string](#string) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| update_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| scope | [TemplateScope](#paas-manifest-v1-TemplateScope) |  |  |
| published_version | [int32](#int32) |  | The version published to the Organization, 0 when none is. |






<a name="paas-manifest-v1-TemplateParameter"></a>

### TemplateParameter



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| type | [ParameterType](#paas-manifest-v1-ParameterType) |  |  |
| description | [string](#string) |  |  |
| default_value | [string](#string) | optional | Absent means a value has to be given. |






<a name="paas-manifest-v1-TemplateSource"></a>

### TemplateSource
TemplateSource applies one version of a template of the Project.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| template_id | [string](#string) |  |  |
| version | [int32](#int32) |  |  |
| parameters | [TemplateSource.ParametersEntry](#paas-manifest-v1-TemplateSource-ParametersEntry) | repeated | Values by parameter name; the version&#39;s defaults fill the rest. |






<a name="paas-manifest-v1-TemplateSource-ParametersEntry"></a>

### TemplateSource.ParametersEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-manifest-v1-TemplateVersion"></a>

### TemplateVersion



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| template_id | [string](#string) |  |  |
| version | [int32](#int32) |  |  |
| parameters | [TemplateParameter](#paas-manifest-v1-TemplateParameter) | repeated |  |
| manifest | [string](#string) |  |  |
| created_by | [string](#string) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-manifest-v1-UnpublishTemplateRequest"></a>

### UnpublishTemplateRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| template_id | [string](#string) |  |  |






<a name="paas-manifest-v1-UnpublishTemplateResponse"></a>

### UnpublishTemplateResponse






 


<a name="paas-manifest-v1-ApplyStatus"></a>

### ApplyStatus


| Name | Number | Description |
| ---- | ------ | ----------- |
| APPLY_STATUS_UNSPECIFIED | 0 |  |
| APPLY_STATUS_CREATED | 1 |  |
| APPLY_STATUS_UPDATED | 2 |  |
| APPLY_STATUS_UNCHANGED | 3 |  |
| APPLY_STATUS_PENDING | 4 | A dependency was not ready in time; plan and apply again. |
| APPLY_STATUS_FAILED | 5 |  |
| APPLY_STATUS_SKIPPED | 6 | Not attempted because the run stopped. |



<a name="paas-manifest-v1-ParameterType"></a>

### ParameterType


| Name | Number | Description |
| ---- | ------ | ----------- |
| PARAMETER_TYPE_UNSPECIFIED | 0 |  |
| PARAMETER_TYPE_STRING | 1 |  |
| PARAMETER_TYPE_INTEGER | 2 | Integer and boolean values can only replace a whole string value. |
| PARAMETER_TYPE_BOOLEAN | 3 |  |



<a name="paas-manifest-v1-PlanAction"></a>

### PlanAction


| Name | Number | Description |
| ---- | ------ | ----------- |
| PLAN_ACTION_UNSPECIFIED | 0 |  |
| PLAN_ACTION_UNCHANGED | 1 |  |
| PLAN_ACTION_CREATE | 2 |  |
| PLAN_ACTION_UPDATE | 3 |  |
| PLAN_ACTION_REPLACE | 4 | Needs a delete and recreate, which ApplyManifest refuses. |



<a name="paas-manifest-v1-TemplateScope"></a>

### TemplateScope


| Name | Number | Description |
| ---- | ------ | ----------- |
| TEMPLATE_SCOPE_UNSPECIFIED | 0 |  |
| TEMPLATE_SCOPE_PROJECT | 1 | Owned by the Project that asks. |
| TEMPLATE_SCOPE_ORGANIZATION | 2 | Published by another Project of the same Organization. |
| TEMPLATE_SCOPE_COMMON | 3 | Registered by the platform for every Project. |


 

 


<a name="paas-manifest-v1-ManifestService"></a>

### ManifestService
ADR-0179. Applies declarative manifests (ADR-0130) from the UI and from AI agents.
It holds no apply results or state; the only thing stored is registered templates. Resources are
read and written by forwarding the caller&#39;s token as it is, and each service authorizes the
caller themselves. The entry permission for plan / apply is manifest.apply, and for templates
manifest.template.*.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| PlanManifest | [PlanManifestRequest](#paas-manifest-v1-PlanManifestRequest) | [PlanManifestResponse](#paas-manifest-v1-PlanManifestResponse) | PlanManifest reads only: it reports what ApplyManifest would do. |
| ApplyManifest | [ApplyManifestRequest](#paas-manifest-v1-ApplyManifestRequest) | [ApplyManifestResponse](#paas-manifest-v1-ApplyManifestResponse) stream | ApplyManifest applies the manifest if it still plans to what plan_hash names, and streams one response per resource. Replacements and pruning are not supported. |
| CreateTemplate | [CreateTemplateRequest](#paas-manifest-v1-CreateTemplateRequest) | [Template](#paas-manifest-v1-Template) | Templates (ADR-0179 decision 3) are registered manifests with parameters. Versions are immutable. A Project reads its own templates, the versions published to its Organization, and the common templates the platform registers; it changes only its own. |
| AddTemplateVersion | [AddTemplateVersionRequest](#paas-manifest-v1-AddTemplateVersionRequest) | [TemplateVersion](#paas-manifest-v1-TemplateVersion) |  |
| ListTemplates | [ListTemplatesRequest](#paas-manifest-v1-ListTemplatesRequest) | [ListTemplatesResponse](#paas-manifest-v1-ListTemplatesResponse) |  |
| GetTemplate | [GetTemplateRequest](#paas-manifest-v1-GetTemplateRequest) | [GetTemplateResponse](#paas-manifest-v1-GetTemplateResponse) |  |
| DeleteTemplate | [DeleteTemplateRequest](#paas-manifest-v1-DeleteTemplateRequest) | [DeleteTemplateResponse](#paas-manifest-v1-DeleteTemplateResponse) |  |
| PublishTemplate | [PublishTemplateRequest](#paas-manifest-v1-PublishTemplateRequest) | [Template](#paas-manifest-v1-Template) | PublishTemplate makes one version of the Project&#39;s template readable by every Project of its Organization that uses the manifest service. Only an owner of the Organization may call it. |
| UnpublishTemplate | [UnpublishTemplateRequest](#paas-manifest-v1-UnpublishTemplateRequest) | [UnpublishTemplateResponse](#paas-manifest-v1-UnpublishTemplateResponse) | UnpublishTemplate withdraws the publication: an owner of the Organization, or who may delete templates in the owning Project. |

 



<a name="paas_metering_v1_metering-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/metering/v1/metering.proto



<a name="paas-metering-v1-GetOrganizationProjectUsageRequest"></a>

### GetOrganizationProjectUsageRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| organization_id | [string](#string) |  | Target of authorization. PermissionDenied if the caller is not an owner of this Organization. |
| project_id | [string](#string) |  | Project whose usage is read. It may be a deleted one. |
| start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | The following have the same meaning as in GetProjectUsageRequest. |
| end_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| granularity | [Granularity](#paas-metering-v1-Granularity) |  |  |
| meters | [string](#string) | repeated |  |
| group_by | [GroupBy](#paas-metering-v1-GroupBy) |  |  |
| services | [string](#string) | repeated |  |






<a name="paas-metering-v1-GetProjectUsageRequest"></a>

### GetProjectUsageRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Period [start, end). Aggregated after rounding down / up to the granularity boundaries (UTC). |
| end_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| granularity | [Granularity](#paas-metering-v1-Granularity) |  |  |
| meters | [string](#string) | repeated | Target meters. All meters if empty. |
| group_by | [GroupBy](#paas-metering-v1-GroupBy) |  |  |
| services | [string](#string) | repeated | Target services. All services if empty. Both the total and the breakdown follow this filter regardless of group_by. |






<a name="paas-metering-v1-GetProjectUsageResponse"></a>

### GetProjectUsageResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| series | [UsageSeries](#paas-metering-v1-UsageSeries) | repeated |  |
| incomplete_periods | [int32](#int32) |  | Number of points that include missing data (complete=false), for annotation on screen. |






<a name="paas-metering-v1-ListMetersRequest"></a>

### ListMetersRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  | Target of authorization. Meters themselves do not depend on a Project, but permission on a Project is required as for other RPCs. |






<a name="paas-metering-v1-ListMetersResponse"></a>

### ListMetersResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| meters | [Meter](#paas-metering-v1-Meter) | repeated |  |






<a name="paas-metering-v1-Meter"></a>

### Meter



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| unit | [string](#string) |  |  |
| service | [string](#string) |  | Service that produces the meter. Empty for meters such as compute whose service differs by value. |






<a name="paas-metering-v1-UsagePoint"></a>

### UsagePoint



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Start of the period (UTC). |
| quantity | [string](#string) | optional | Decimal string (byte_seconds can exceed the exact range of float64). The sum of the complete parts; unset when there is no complete part (distinct from 0). |
| complete | [bool](#bool) |  | True only when the whole period is available. |






<a name="paas-metering-v1-UsageSeries"></a>

### UsageSeries
UsageSeries is the time series of one meter (and of one service when group_by=SERVICE).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| meter | [string](#string) |  |  |
| service | [string](#string) |  | Set only when group_by=SERVICE. |
| unit | [string](#string) |  | Unit of quantity (base units such as core_seconds, byte_seconds and seconds). |
| points | [UsagePoint](#paas-metering-v1-UsagePoint) | repeated | Ascending by start. Points for periods without usage are not returned. |





 


<a name="paas-metering-v1-Granularity"></a>

### Granularity
Granularity is the period represented by one point of a time series.

| Name | Number | Description |
| ---- | ------ | ----------- |
| GRANULARITY_UNSPECIFIED | 0 |  |
| GRANULARITY_HOUR | 1 | 1 hour (UTC). Recent data only (up to the retention of hourly granularity). |
| GRANULARITY_DAY | 2 | 1 day (UTC). |
| GRANULARITY_MONTH | 3 | 1 month (UTC). Sum of daily values. |



<a name="paas-metering-v1-GroupBy"></a>

### GroupBy
GroupBy is the granularity of the breakdown of a series.

| Name | Number | Description |
| ---- | ------ | ----------- |
| GROUP_BY_UNSPECIFIED | 0 | Same as GROUP_BY_NONE. |
| GROUP_BY_NONE | 1 | Sums across services. |
| GROUP_BY_SERVICE | 2 | Splits the series by service. |


 

 


<a name="paas-metering-v1-MeteringService"></a>

### MeteringService
ADR-0123, metering-service-design.md 6.1. Usage queries for tenants. Every RPC takes project_id,
and authorization is decided by metering.usage.read on project_id. Only rows of the request&#39;s
project_id are returned; Organization-level aggregates are not. No monetary amounts are returned
(billing is a separate service). Day and month boundaries are UTC.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| GetProjectUsage | [GetProjectUsageRequest](#paas-metering-v1-GetProjectUsageRequest) | [GetProjectUsageResponse](#paas-metering-v1-GetProjectUsageResponse) |  |
| GetOrganizationProjectUsage | [GetOrganizationProjectUsageRequest](#paas-metering-v1-GetOrganizationProjectUsageRequest) | [GetProjectUsageResponse](#paas-metering-v1-GetProjectUsageResponse) | GetOrganizationProjectUsage returns the usage of a Project in an Organization, including deleted ones, to the owners of the Organization (DES-20, IMP-49). After a Project is deleted there is no permission on project_id any more, so GetProjectUsage cannot read it. Authorization is being an owner of organization_id, and the only rows returned are those whose own organization_id matches the request. |
| ListMeters | [ListMetersRequest](#paas-metering-v1-ListMetersRequest) | [ListMetersResponse](#paas-metering-v1-ListMetersResponse) |  |

 



<a name="paas_metering_v1_usage_source-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/metering/v1/usage_source.proto



<a name="paas-metering-v1-ClusterRetention"></a>

### ClusterRetention
ClusterRetention is the per-cluster Prometheus retention reported by a source spanning multiple
clusters. Metering learns how far back it can refetch (the backfill limit) and warns if it is
too short.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| cluster_id | [string](#string) |  |  |
| retention_seconds | [int64](#int64) |  | storage.tsdb.retention.time converted to seconds (the default of 15 days if unset). If there is only a size-based limit and no time limit, the period cannot be determined, so this message is not included at all. |






<a name="paas-metering-v1-GetIntervalUsageRequest"></a>

### GetIntervalUsageRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| meters | [string](#string) | repeated | Non-empty. Only meters declared as INTERVAL in ListSupportedMeters can be specified. |
| start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Period [start, end). start &lt; end, and neither has to be aligned to the hour. |
| end_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-metering-v1-GetIntervalUsageResponse"></a>

### GetIntervalUsageResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| values | [IntervalValue](#paas-metering-v1-IntervalValue) | repeated |  |
| partial_failures | [PartialFailure](#paas-metering-v1-PartialFailure) | repeated |  |
| next_page_token | [string](#string) |  |  |
| cluster_retentions | [ClusterRetention](#paas-metering-v1-ClusterRetention) | repeated | Retention of the clusters that could be obtained. Clusters that could not be obtained are not included (fetching usage does not fail because of it). |






<a name="paas-metering-v1-GetSnapshotRequest"></a>

### GetSnapshotRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| meters | [string](#string) | repeated | Non-empty. Only meters declared as SNAPSHOT in ListSupportedMeters can be specified. |
| page_size | [int32](#int32) |  | At least 1 and at most the source&#39;s limit. 0 means the source&#39;s default. |
| page_token | [string](#string) |  |  |






<a name="paas-metering-v1-GetSnapshotResponse"></a>

### GetSnapshotResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| values | [SnapshotValue](#paas-metering-v1-SnapshotValue) | repeated |  |
| measure_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Time this value was measured. For sources that do not measure on every call, it is earlier than the call time. Metering does not count the same measured_at twice. |
| next_page_token | [string](#string) |  |  |






<a name="paas-metering-v1-IntervalValue"></a>

### IntervalValue



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| cluster_id | [string](#string) |  | Set only by sources that span multiple clusters (workloadobs-admin). Empty otherwise. |
| service | [string](#string) |  | Breakdown dimension. For compute, application, function, job or database; otherwise a fixed service name per meter (build). |
| meter | [string](#string) |  |  |
| quantity | [double](#double) |  | Value in base units (for example seconds, core_seconds, byte_seconds). |
| unit | [string](#string) |  |  |






<a name="paas-metering-v1-ListSupportedMetersRequest"></a>

### ListSupportedMetersRequest







<a name="paas-metering-v1-ListSupportedMetersResponse"></a>

### ListSupportedMetersResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| meters | [SupportedMeter](#paas-metering-v1-SupportedMeter) | repeated |  |






<a name="paas-metering-v1-PartialFailure"></a>

### PartialFailure
PartialFailure expresses that, in a source spanning multiple clusters, only some clusters could
not be fetched. The whole call is not failed, and Metering records only the failed clusters&#39;
periods as failed.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| cluster_id | [string](#string) |  |  |
| reason | [string](#string) |  |  |






<a name="paas-metering-v1-SnapshotValue"></a>

### SnapshotValue



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| meter | [string](#string) |  |  |
| value | [double](#double) |  | Value in base units (for example bytes). |
| unit | [string](#string) |  | For example &#34;bytes&#34;. |






<a name="paas-metering-v1-SupportedMeter"></a>

### SupportedMeter



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| meter | [string](#string) |  | Meter name. For example &#34;registry_storage&#34;, &#34;build&#34;, &#34;compute_cpu&#34;. |
| kind | [MeterKind](#paas-metering-v1-MeterKind) |  |  |





 


<a name="paas-metering-v1-MeterKind"></a>

### MeterKind
MeterKind is the kind of RPC used to fetch a meter.

| Name | Number | Description |
| ---- | ------ | ----------- |
| METER_KIND_UNSPECIFIED | 0 |  |
| METER_KIND_SNAPSHOT | 1 | Fetched with GetSnapshot (capacity meters). |
| METER_KIND_INTERVAL | 2 | Fetched with GetIntervalUsage (build, compute_*). |


 

 


<a name="paas-metering-v1-UsageSourceService"></a>

### UsageSourceService
ADR-0123. RPCs implemented by the &#34;sources&#34; of per-Project usage (registry-admin,
storage-controller, build-admin, database-admin, workloadobs-admin) and called by Metering.
Kept in one place so that there is no implicit contract such as metric names, and a field rename
becomes a compile error.

Callers are limited to trusted system services (trusted_system_service claim). Tenants,
Operators and unauthenticated callers are rejected. The guard is decided by Caller alone, and
CheckPermission is not used. Served only on the internal listener, not on Traefik&#39;s external
router.

Responses carry no internal information about a Project (only project_id and numbers). Usage
that belongs to no Project, such as system buckets, is not included.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListSupportedMeters | [ListSupportedMetersRequest](#paas-metering-v1-ListSupportedMetersRequest) | [ListSupportedMetersResponse](#paas-metering-v1-ListSupportedMetersResponse) | Declares the meters this source can return and the kind of RPC that returns each. Metering calls only the declared meters, with RPCs of the declared kind. |
| GetSnapshot | [GetSnapshotRequest](#paas-metering-v1-GetSnapshotRequest) | [GetSnapshotResponse](#paas-metering-v1-GetSnapshotResponse) | Snapshot type. Returns per-Project values of the most recent measurement. Past values cannot be obtained. A heavy measurement is not performed on every call; the latest result held by the source is returned (measure_time). |
| GetIntervalUsage | [GetIntervalUsageRequest](#paas-metering-v1-GetIntervalUsageRequest) | [GetIntervalUsageResponse](#paas-metering-v1-GetIntervalUsageResponse) | Interval type. Computes usage for the period [start, end) from the source&#39;s system of record and returns it. Calling it any number of times for the same period gives the same result (an unfinished interval is cut off at the end of the period). |

 



<a name="paas_notification_v1_notification_common-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/notification/v1/notification_common.proto


 


<a name="paas-notification-v1-Scope"></a>

### Scope
Breadth of delivery of an event as declared by the sending service (design doc section 3.3 and chapter 4).

| Name | Number | Description |
| ---- | ------ | ----------- |
| SCOPE_UNSPECIFIED | 0 |  |
| SCOPE_PRINCIPAL | 1 |  |
| SCOPE_PROJECT | 2 |  |
| SCOPE_GLOBAL | 3 |  |
| SCOPE_OPERATOR | 4 |  |



<a name="paas-notification-v1-Severity"></a>

### Severity
Severity declared by the sending service. Like scope, it is a required self-declared field, and
the worker does not validate the meaning of the value (treated as in section 3.3, like
event_type). Only three levels (no CRITICAL, decided on 2026-09-24).

| Name | Number | Description |
| ---- | ------ | ----------- |
| SEVERITY_UNSPECIFIED | 0 |  |
| SEVERITY_INFO | 1 |  |
| SEVERITY_WARNING | 2 |  |
| SEVERITY_ERROR | 3 |  |


 

 

 



<a name="paas_notification_v1_notification_destination-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/notification/v1/notification_destination.proto



<a name="paas-notification-v1-CreateDestinationRequest"></a>

### CreateDestinationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  | Required for PROJECT destinations, empty for PLATFORM destinations (NotificationPlatformAdminService). |
| channel | [DestinationChannel](#paas-notification-v1-DestinationChannel) |  |  |
| name | [string](#string) |  |  |
| webhook_url | [string](#string) |  | Write-only. It does not appear in responses, logs or audit. |
| event_type_prefixes | [string](#string) | repeated |  |
| min_severity | [Severity](#paas-notification-v1-Severity) |  | SEVERITY_UNSPECIFIED is treated as INFO (everything). |






<a name="paas-notification-v1-CreateDestinationResponse"></a>

### CreateDestinationResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| destination | [Destination](#paas-notification-v1-Destination) |  |  |






<a name="paas-notification-v1-DeleteDestinationRequest"></a>

### DeleteDestinationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| destination_id | [string](#string) |  |  |






<a name="paas-notification-v1-DeleteDestinationResponse"></a>

### DeleteDestinationResponse







<a name="paas-notification-v1-Destination"></a>

### Destination



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| destination_id | [string](#string) |  |  |
| scope | [DestinationScope](#paas-notification-v1-DestinationScope) |  |  |
| project_id | [string](#string) |  | The Project when scope=PROJECT. Empty for PLATFORM. |
| channel | [DestinationChannel](#paas-notification-v1-DestinationChannel) |  |  |
| name | [string](#string) |  |  |
| webhook_host | [string](#string) |  | Host of the Webhook URL (for display). |
| webhook_fingerprint | [string](#string) |  | Fingerprint of the tail of the Webhook URL (a value only for telling two Webhooks apart). |
| event_type_prefixes | [string](#string) | repeated | All event_types if empty. |
| min_severity | [Severity](#paas-notification-v1-Severity) |  |  |
| enabled | [bool](#bool) |  |  |
| disabled_reason | [string](#string) |  | Reason for enabled=false (such as automatic disabling after consecutive failures). |
| created_by | [string](#string) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| update_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| webhook_url | [string](#string) |  | Write-only value used only in resource of UpdateDestinationRequest. It is not included in responses (only webhook_host and the fingerprint). It must be in the format of the same channel. |
| etag | [string](#string) |  | Opaque string. Required in resource.etag of UpdateDestination, which fails with ABORTED if a changeable field has changed since it was read. |






<a name="paas-notification-v1-GetDestinationRequest"></a>

### GetDestinationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| destination_id | [string](#string) |  |  |






<a name="paas-notification-v1-GetDestinationResponse"></a>

### GetDestinationResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| destination | [Destination](#paas-notification-v1-Destination) |  |  |






<a name="paas-notification-v1-ListDestinationsRequest"></a>

### ListDestinationsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  | Required for PROJECT destinations, empty for PLATFORM destinations. |






<a name="paas-notification-v1-ListDestinationsResponse"></a>

### ListDestinationsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| destinations | [Destination](#paas-notification-v1-Destination) | repeated |  |






<a name="paas-notification-v1-TestDestinationRequest"></a>

### TestDestinationRequest
Sends one test message to the destination. No connectivity check is made at registration, so check explicitly with this.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| destination_id | [string](#string) |  |  |






<a name="paas-notification-v1-TestDestinationResponse"></a>

### TestDestinationResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| http_status | [int32](#int32) |  | HTTP status returned by the destination. 0 if it could not be reached. |
| delivered | [bool](#bool) |  | true on success (2xx). |
| error | [string](#string) |  | Reason for failure (does not include the URL or the other party&#39;s response body). |






<a name="paas-notification-v1-UpdateDestinationRequest"></a>

### UpdateDestinationRequest
Replaces only the fields listed in update_mask with the values of resource. The changeable ones
are name, webhook_url, event_type_prefixes (can also be emptied), min_severity and enabled.
enabled=true re-enables it (disabled_reason and the consecutive failure count are reset too),
and false disables it manually. Fields not listed are not changed. Other paths are INVALID_ARGUMENT.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| destination_id | [string](#string) |  |  |
| resource | [Destination](#paas-notification-v1-Destination) |  |  |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |






<a name="paas-notification-v1-UpdateDestinationResponse"></a>

### UpdateDestinationResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| destination | [Destination](#paas-notification-v1-Destination) |  |  |





 


<a name="paas-notification-v1-DestinationChannel"></a>

### DestinationChannel


| Name | Number | Description |
| ---- | ------ | ----------- |
| DESTINATION_CHANNEL_UNSPECIFIED | 0 |  |
| DESTINATION_CHANNEL_SLACK | 1 |  |
| DESTINATION_CHANNEL_DISCORD | 2 |  |



<a name="paas-notification-v1-DestinationScope"></a>

### DestinationScope


| Name | Number | Description |
| ---- | ------ | ----------- |
| DESTINATION_SCOPE_UNSPECIFIED | 0 |  |
| DESTINATION_SCOPE_PLATFORM | 1 |  |
| DESTINATION_SCOPE_PROJECT | 2 |  |


 

 

 



<a name="paas_notification_v1_notification-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/notification/v1/notification.proto



<a name="paas-notification-v1-GetUnreadCountRequest"></a>

### GetUnreadCountRequest







<a name="paas-notification-v1-GetUnreadCountResponse"></a>

### GetUnreadCountResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| unread_count | [int64](#int64) |  |  |






<a name="paas-notification-v1-ListNotificationsRequest"></a>

### ListNotificationsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| unread_only | [bool](#bool) |  | If true, returns only unread ones. |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  | Opaque encoding of the (occur_time, id) keyset cursor. |
| min_severity | [Severity](#paas-notification-v1-Severity) |  | No filter if SEVERITY_UNSPECIFIED (the default). If specified, returns only notifications with severity &gt;= this value (in the order SEVERITY_INFO &lt; SEVERITY_WARNING &lt; SEVERITY_ERROR). |






<a name="paas-notification-v1-ListNotificationsResponse"></a>

### ListNotificationsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| notifications | [Notification](#paas-notification-v1-Notification) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-notification-v1-MarkAllAsReadRequest"></a>

### MarkAllAsReadRequest







<a name="paas-notification-v1-MarkAllAsReadResponse"></a>

### MarkAllAsReadResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| marked_count | [int64](#int64) |  | Number marked as read (for updating the Web Console badge). |






<a name="paas-notification-v1-MarkAsReadRequest"></a>

### MarkAsReadRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| notification_id | [string](#string) |  |  |






<a name="paas-notification-v1-MarkAsReadResponse"></a>

### MarkAsReadResponse







<a name="paas-notification-v1-Notification"></a>

### Notification
One row of notification_events in design doc chapter 5 plus the read state for the caller.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| notification_id | [string](#string) |  | ULID. Key for deduplication and idempotency. |
| event_type | [string](#string) |  | Free-form string for display. The worker does not validate the value (design doc section 3.3). |
| source_service | [string](#string) |  |  |
| scope | [Scope](#paas-notification-v1-Scope) |  |  |
| project_id | [string](#string) |  | Set only for scope=PROJECT. |
| principal_id | [string](#string) |  | Set only for scope=PRINCIPAL. |
| occur_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| payload | [string](#string) |  | Data specific to the event. A JSON string (used for display in the Web Console). |
| read_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | null (the default) if unread by the calling principal. Corresponds to notification_reads.read_at in design doc chapter 5. |
| severity | [Severity](#paas-notification-v1-Severity) |  |  |






<a name="paas-notification-v1-WatchNotificationsRequest"></a>

### WatchNotificationsRequest






 

 

 


<a name="paas-notification-v1-NotificationService"></a>

### NotificationService
notification-service-design.md chapters 2 and 7. Defines NotificationService for tenants / CLI and
the Notification message shared by ingest and query.

The recipient is always the calling principal taken from Traefik&#39;s ForwardAuth headers and is not
included in request fields (the same policy as GetCurrentUser, &#34;no querying on behalf of another
principal&#34;, web-console-design.md chapter 9).

Ingest (internal only) is provided by NotificationIngestService (notification_ingest.proto).
Queries for Operators and trusted system services are NotificationPlatformAdminService
(notification_platform.proto, reusing the same message types).

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListNotifications | [ListNotificationsRequest](#paas-notification-v1-ListNotificationsRequest) | [ListNotificationsResponse](#paas-notification-v1-ListNotificationsResponse) |  |
| WatchNotifications | [WatchNotificationsRequest](#paas-notification-v1-WatchNotificationsRequest) | [Notification](#paas-notification-v1-Notification) stream | Streams the notifications stored after the call. The server ends the stream without an error when the caller&#39;s token expires: open it again and use ListNotifications for what arrived in between. |
| MarkAsRead | [MarkAsReadRequest](#paas-notification-v1-MarkAsReadRequest) | [MarkAsReadResponse](#paas-notification-v1-MarkAsReadResponse) |  |
| MarkAllAsRead | [MarkAllAsReadRequest](#paas-notification-v1-MarkAllAsReadRequest) | [MarkAllAsReadResponse](#paas-notification-v1-MarkAllAsReadResponse) |  |
| GetUnreadCount | [GetUnreadCountRequest](#paas-notification-v1-GetUnreadCountRequest) | [GetUnreadCountResponse](#paas-notification-v1-GetUnreadCountResponse) |  |
| CreateDestination | [CreateDestinationRequest](#paas-notification-v1-CreateDestinationRequest) | [CreateDestinationResponse](#paas-notification-v1-CreateDestinationResponse) |  |
| ListDestinations | [ListDestinationsRequest](#paas-notification-v1-ListDestinationsRequest) | [ListDestinationsResponse](#paas-notification-v1-ListDestinationsResponse) |  |
| GetDestination | [GetDestinationRequest](#paas-notification-v1-GetDestinationRequest) | [GetDestinationResponse](#paas-notification-v1-GetDestinationResponse) |  |
| UpdateDestination | [UpdateDestinationRequest](#paas-notification-v1-UpdateDestinationRequest) | [UpdateDestinationResponse](#paas-notification-v1-UpdateDestinationResponse) | resource.etag is required: INVALID_ARGUMENT if missing, ABORTED if stale. |
| DeleteDestination | [DeleteDestinationRequest](#paas-notification-v1-DeleteDestinationRequest) | [DeleteDestinationResponse](#paas-notification-v1-DeleteDestinationResponse) |  |
| TestDestination | [TestDestinationRequest](#paas-notification-v1-TestDestinationRequest) | [TestDestinationResponse](#paas-notification-v1-TestDestinationResponse) |  |

 



<a name="paas_notification_v1_notification_ingest-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/notification/v1/notification_ingest.proto



<a name="paas-notification-v1-EventResult"></a>

### EventResult



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| notification_event_id | [string](#string) |  | Same as NotificationEvent.id of the request. |
| status | [EventStatus](#paas-notification-v1-EventStatus) |  |  |
| reason | [string](#string) |  | Human-readable reason for REJECTED_* (for logs and diagnosis). |






<a name="paas-notification-v1-NotificationEvent"></a>

### NotificationEvent
Input envelope dedicated to ingest (section 3.1). It is separate from Notification so that it
does not carry query-only fields such as read_at.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| notification_event_id | [string](#string) |  | ULID. Idempotency key. |
| event_type | [string](#string) |  |  |
| scope | [Scope](#paas-notification-v1-Scope) |  |  |
| project_id | [string](#string) |  | Required for scope=PROJECT. |
| principal_id | [string](#string) |  | Required for scope=PRINCIPAL. |
| occur_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| payload | [string](#string) |  |  |
| severity | [Severity](#paas-notification-v1-Severity) |  | source_service is not included in the request. It is determined from the authenticated peer (same as audit-writer, section 3.2). |






<a name="paas-notification-v1-PublishEventsRequest"></a>

### PublishEventsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| events | [NotificationEvent](#paas-notification-v1-NotificationEvent) | repeated |  |






<a name="paas-notification-v1-PublishEventsResponse"></a>

### PublishEventsResponse
Returns one result per event, in the same order and number as events.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| results | [EventResult](#paas-notification-v1-EventResult) | repeated |  |





 


<a name="paas-notification-v1-EventStatus"></a>

### EventStatus


| Name | Number | Description |
| ---- | ------ | ----------- |
| EVENT_STATUS_UNSPECIFIED | 0 |  |
| EVENT_STATUS_ACCEPTED | 1 | The write to Postgres succeeded (including recipient resolution). |
| EVENT_STATUS_REJECTED_VALIDATION | 2 | Validation failed. Resending would not succeed, so the sender does not resend. |


 

 


<a name="paas-notification-v1-NotificationIngestService"></a>

### NotificationIngestService
notification-service-design.md chapter 3, ADR-0053. Internal-only ingest exposed by
cmd/notification-worker. It is not exposed externally and does not go through Traefik. Senders
(pkg/platformevents) connect directly with the same mechanism as ADR-0050 (local verification of
the access token plus the trusted system service claim). IAM CheckPermission is not used.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| PublishEvents | [PublishEventsRequest](#paas-notification-v1-PublishEventsRequest) | [PublishEventsResponse](#paas-notification-v1-PublishEventsResponse) | Senders send in batches (unary). At-least-once. Handled idempotently by event ID (section 3.2). event_type is not checked against a catalog (section 3.3). |

 



<a name="paas_organization_v1_organization-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/organization/v1/organization.proto



<a name="paas-organization-v1-AddMemberRequest"></a>

### AddMemberRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| organization_id | [string](#string) |  |  |
| principal_id | [string](#string) |  |  |
| role | [string](#string) |  |  |






<a name="paas-organization-v1-CreateOrganizationRequest"></a>

### CreateOrganizationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| request_id | [string](#string) |  |  |






<a name="paas-organization-v1-GetOrganizationRequest"></a>

### GetOrganizationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| organization_id | [string](#string) |  |  |






<a name="paas-organization-v1-ListMembersRequest"></a>

### ListMembersRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| organization_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-organization-v1-ListMembersResponse"></a>

### ListMembersResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| members | [OrganizationMember](#paas-organization-v1-OrganizationMember) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-organization-v1-ListOrganizationsRequest"></a>

### ListOrganizationsRequest
design doc section 3.1: ListOrganizations returns only the Organizations the calling principal
belongs to (so that the &#34;return everything&#34; of ListProjects is not repeated in a new service).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-organization-v1-ListOrganizationsResponse"></a>

### ListOrganizationsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| organizations | [Organization](#paas-organization-v1-Organization) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-organization-v1-Organization"></a>

### Organization



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| organization_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| created_by | [string](#string) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| update_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-organization-v1-OrganizationMember"></a>

### OrganizationMember
role is either &#34;owner&#34; or &#34;member&#34; (the same two values as the CHECK constraint in
db/organization/migrations 000002, design doc chapter 4). It is a value self-contained in
Organization Service and unrelated to IAM Roles, so it is a plain string rather than role_id.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| organization_id | [string](#string) |  |  |
| principal_id | [string](#string) |  |  |
| role | [string](#string) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-organization-v1-RemoveMemberRequest"></a>

### RemoveMemberRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| organization_id | [string](#string) |  |  |
| principal_id | [string](#string) |  |  |






<a name="paas-organization-v1-RemoveMemberResponse"></a>

### RemoveMemberResponse






 

 

 


<a name="paas-organization-v1-OrganizationService"></a>

### OrganizationService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateOrganization | [CreateOrganizationRequest](#paas-organization-v1-CreateOrganizationRequest) | [Organization](#paas-organization-v1-Organization) |  |
| GetOrganization | [GetOrganizationRequest](#paas-organization-v1-GetOrganizationRequest) | [Organization](#paas-organization-v1-Organization) |  |
| ListOrganizations | [ListOrganizationsRequest](#paas-organization-v1-ListOrganizationsRequest) | [ListOrganizationsResponse](#paas-organization-v1-ListOrganizationsResponse) |  |
| AddMember | [AddMemberRequest](#paas-organization-v1-AddMemberRequest) | [OrganizationMember](#paas-organization-v1-OrganizationMember) | Deliberately not an MCP tool: membership (up to &#34;owner&#34;) is access, and what is granted stays after the agent&#39;s MCP client is removed (ADR-0034). |
| RemoveMember | [RemoveMemberRequest](#paas-organization-v1-RemoveMemberRequest) | [RemoveMemberResponse](#paas-organization-v1-RemoveMemberResponse) |  |
| ListMembers | [ListMembersRequest](#paas-organization-v1-ListMembersRequest) | [ListMembersResponse](#paas-organization-v1-ListMembersResponse) |  |

 



<a name="paas_project_v1_project-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/project/v1/project.proto



<a name="paas-project-v1-AvailableService"></a>

### AvailableService
AvailableService is one service a Project can enable.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  |  |
| description | [string](#string) |  |  |
| required_services | [string](#string) | repeated | required_services are the enableable services this one hard-depends on; EnableService enables them automatically. Services that are always on (e.g. iam) are omitted. |
| optional_services | [string](#string) | repeated | optional_services are the enableable services this one soft-depends on: it works without them but gains features with them. |






<a name="paas-project-v1-CloseTaskRequest"></a>

### CloseTaskRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| task_id | [string](#string) |  |  |






<a name="paas-project-v1-CreateEnvironmentRequest"></a>

### CreateEnvironmentRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| labels | [CreateEnvironmentRequest.LabelsEntry](#paas-project-v1-CreateEnvironmentRequest-LabelsEntry) | repeated |  |
| task_id | [string](#string) |  | task_id makes the new Environment owned by that open Task of the same Project (ADR-0157). Ownership is fixed at creation. Needs the permission to delete Environments too. |






<a name="paas-project-v1-CreateEnvironmentRequest-LabelsEntry"></a>

### CreateEnvironmentRequest.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-project-v1-CreateProjectRequest"></a>

### CreateProjectRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| organization_id | [string](#string) |  | organization_id is the Organization the new Project will belong to (required). The caller must be a member of this Organization - Project Service verifies this via OrganizationPlatformAdminService.CheckMembership before creating the Project (ADR-0058 Decision 4). |






<a name="paas-project-v1-CreateTaskRequest"></a>

### CreateTaskRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| description | [string](#string) |  |  |
| parent_task_id | [string](#string) |  |  |
| ttl_seconds | [int32](#int32) |  |  |
| request_id | [string](#string) |  |  |






<a name="paas-project-v1-DeleteEnvironmentRequest"></a>

### DeleteEnvironmentRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |






<a name="paas-project-v1-DeleteEnvironmentResponse"></a>

### DeleteEnvironmentResponse







<a name="paas-project-v1-DeleteProjectRequest"></a>

### DeleteProjectRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-project-v1-DeleteProjectResponse"></a>

### DeleteProjectResponse







<a name="paas-project-v1-DisableServiceRequest"></a>

### DisableServiceRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| service_name | [string](#string) |  |  |






<a name="paas-project-v1-DisableServiceResponse"></a>

### DisableServiceResponse







<a name="paas-project-v1-EnableServiceRequest"></a>

### EnableServiceRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| service_name | [string](#string) |  |  |






<a name="paas-project-v1-EnableServiceResponse"></a>

### EnableServiceResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| enabled_service | [EnabledService](#paas-project-v1-EnabledService) |  |  |






<a name="paas-project-v1-EnabledService"></a>

### EnabledService



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| service_name | [string](#string) |  |  |
| enable_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| enabled_by | [string](#string) |  |  |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | Output only. Enablement is reflected into authorization asynchronously. While IN_PROGRESS(reason=Enabling), operations of that service may be rejected with FAILED_PRECONDITION. Wait until ListEnabledServices shows AVAILABLE. Do not call the target service to check while waiting (the rejection is cached for a few seconds). |






<a name="paas-project-v1-Environment"></a>

### Environment



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| environment_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| cluster_id | [string](#string) |  | cluster_id is the owning Project&#39;s workload cluster (ADR-0097), so a service holding only the Environment can pick the cluster to talk to. |
| etag | [string](#string) |  | Opaque string. Required in resource.etag of UpdateEnvironment, which fails with ABORTED if the resource changed since it was read. |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | Provisioning state of the Environment (ADR-0136, DES-17). Output only. Filled in only by CreateEnvironment, GetEnvironment and ListEnvironments. Determined from the CRD conditions recorded by the Orchestrator. The CRD does not exist until a workload is created, and in the meantime it is IN_PROGRESS/AwaitingProvisioning. Empty (unknown) if the cluster is unreachable. |
| labels | [Environment.LabelsEntry](#paas-project-v1-Environment-LabelsEntry) | repeated | labels records who manages the Environment (ADR-0130 decision 16). Only the reserved key &#34;paas.dev/managed-by&#34; is accepted; `minerva apply --prune` deletes only resources carrying its own manager value. |
| cluster_arch | [string](#string) |  | cluster_arch is the CPU architecture of that cluster, &#34;amd64&#34; or &#34;arm64&#34; (ADR-0144). Output only. Buildpacks builds, and so Function deployment from source, are not available on arm64. |
| task_id | [string](#string) |  | task_id is the Task that owns the Environment (ADR-0157): it is deleted when the Task expires or is closed. Empty for an Environment no Task owns. Output only. |






<a name="paas-project-v1-Environment-LabelsEntry"></a>

### Environment.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-project-v1-ExtendTaskRequest"></a>

### ExtendTaskRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| task_id | [string](#string) |  |  |
| ttl_seconds | [int32](#int32) |  |  |






<a name="paas-project-v1-GetEnvironmentRequest"></a>

### GetEnvironmentRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |






<a name="paas-project-v1-GetProjectRequest"></a>

### GetProjectRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-project-v1-GetTaskRequest"></a>

### GetTaskRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| task_id | [string](#string) |  |  |






<a name="paas-project-v1-ListAvailableServicesRequest"></a>

### ListAvailableServicesRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-project-v1-ListAvailableServicesResponse"></a>

### ListAvailableServicesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| services | [AvailableService](#paas-project-v1-AvailableService) | repeated |  |
| always_on_services | [string](#string) | repeated | always_on_services names the registered services every Project has without EnableService, so a client can tell whether this installation has one. |






<a name="paas-project-v1-ListEnabledServicesRequest"></a>

### ListEnabledServicesRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-project-v1-ListEnabledServicesResponse"></a>

### ListEnabledServicesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| enabled_services | [EnabledService](#paas-project-v1-EnabledService) | repeated |  |






<a name="paas-project-v1-ListEnvironmentsRequest"></a>

### ListEnvironmentsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |
| name | [string](#string) |  |  |






<a name="paas-project-v1-ListEnvironmentsResponse"></a>

### ListEnvironmentsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| environments | [Environment](#paas-project-v1-Environment) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-project-v1-ListProjectsRequest"></a>

### ListProjectsRequest
ADR-0058 Decision 5: filtered to the Projects belonging to any
Organization the caller (resolved from ForwardAuth headers, not a request
field) is a member of - replacing the former unconditional &#34;return
everything&#34; YAGNI placeholder (project-service-design.md chapters 5/8).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |
| organization_id | [string](#string) |  | organization_id, if set, narrows the result to Projects belonging to this single Organization instead of every Organization the caller is a member of. The caller must be a member of organization_id. |






<a name="paas-project-v1-ListProjectsResponse"></a>

### ListProjectsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| projects | [Project](#paas-project-v1-Project) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-project-v1-ListTasksRequest"></a>

### ListTasksRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-project-v1-ListTasksResponse"></a>

### ListTasksResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| tasks | [Task](#paas-project-v1-Task) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-project-v1-Project"></a>

### Project



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| created_by | [string](#string) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| update_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| organization_id | [string](#string) |  | organization_id is the Organization this Project belongs to (required, immutable - ADR-0058 Decision 3/4). Set on creation via CreateProjectRequest.organization_id. |
| state | [ProjectState](#paas-project-v1-ProjectState) |  | state is the lifecycle state (ADR-0074 Decision 1). delete_request_time is set from DELETE_REQUESTED onward. |
| delete_request_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| grace_period_expire_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | grace_period_expire_time is when a DELETE_REQUESTED Project stops being restorable and its cleanup cascade starts (delete_request_time plus the grace period). Unset in every other state. |
| cluster_id | [string](#string) |  | cluster_id is the workload cluster every Environment and Application of this Project runs on (ADR-0097). Assigned once at creation (fill-first) and never changed. |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | status is the common view of state (ADR-0136); state stays because IAM authorization and ProjectStateChanged consumers decide from it. ACTIVE is AVAILABLE (IN_PROGRESS/Provisioning while the creator still sets it up), DELETE_REQUESTED is DELETING/DeleteRequested (restorable until grace_period_expire_time), DELETING is DELETING/Deleting - or DELETING/AwaitingOperator once the cascade has stalled - and DELETED is DELETED. |
| cluster_arch | [string](#string) |  | cluster_arch is the CPU architecture of that cluster, &#34;amd64&#34; or &#34;arm64&#34; (ADR-0144). Output only. Buildpacks builds, and so Function deployment from source, are not available on arm64. |
| etag | [string](#string) |  | Opaque string. Required in resource.etag of UpdateProject, which fails with ABORTED if a changeable field has changed since it was read. |






<a name="paas-project-v1-Task"></a>

### Task
Task is a unit of temporary work (ADR-0157). It owns the Environments created
with its task_id and deletes them when it expires or is closed.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| task_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| parent_task_id | [string](#string) |  | parent_task_id is set on a child Task: closing the parent closes it too. |
| description | [string](#string) |  |  |
| created_by | [string](#string) |  | created_by is the principal that created the Task; client_id is the OAuth client it used, if any. |
| client_id | [string](#string) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| expire_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | status is AVAILABLE/Active while open, DELETING/Closing or DELETING/DeletionBlocked while being cleaned up and DELETED/Closed afterwards. |
| close_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-project-v1-UndeleteProjectRequest"></a>

### UndeleteProjectRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-project-v1-UpdateEnvironmentRequest"></a>

### UpdateEnvironmentRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| resource | [Environment](#paas-project-v1-Environment) |  |  |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |






<a name="paas-project-v1-UpdateProjectRequest"></a>

### UpdateProjectRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| resource | [Project](#paas-project-v1-Project) |  |  |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |





 


<a name="paas-project-v1-ProjectState"></a>

### ProjectState


| Name | Number | Description |
| ---- | ------ | ----------- |
| PROJECT_STATE_UNSPECIFIED | 0 |  |
| PROJECT_STATE_ACTIVE | 1 | ACTIVE: normal operation. |
| PROJECT_STATE_DELETE_REQUESTED | 2 | DELETE_REQUESTED: DeleteProject was called; in the grace period, restorable with UndeleteProject. |
| PROJECT_STATE_DELETING | 3 | DELETING: the grace period ended and the cleanup cascade is running; not restorable. |
| PROJECT_STATE_DELETED | 4 | DELETED: cleanup finished; a tombstone that keeps the Project ID from being reused. |


 

 


<a name="paas-project-v1-ProjectService"></a>

### ProjectService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateProject | [CreateProjectRequest](#paas-project-v1-CreateProjectRequest) | [Project](#paas-project-v1-Project) |  |
| GetProject | [GetProjectRequest](#paas-project-v1-GetProjectRequest) | [Project](#paas-project-v1-Project) |  |
| ListProjects | [ListProjectsRequest](#paas-project-v1-ListProjectsRequest) | [ListProjectsResponse](#paas-project-v1-ListProjectsResponse) |  |
| DeleteProject | [DeleteProjectRequest](#paas-project-v1-DeleteProjectRequest) | [DeleteProjectResponse](#paas-project-v1-DeleteProjectResponse) |  |
| UndeleteProject | [UndeleteProjectRequest](#paas-project-v1-UndeleteProjectRequest) | [Project](#paas-project-v1-Project) |  |
| UpdateProject | [UpdateProjectRequest](#paas-project-v1-UpdateProjectRequest) | [Project](#paas-project-v1-Project) |  |
| CreateEnvironment | [CreateEnvironmentRequest](#paas-project-v1-CreateEnvironmentRequest) | [Environment](#paas-project-v1-Environment) |  |
| GetEnvironment | [GetEnvironmentRequest](#paas-project-v1-GetEnvironmentRequest) | [Environment](#paas-project-v1-Environment) |  |
| ListEnvironments | [ListEnvironmentsRequest](#paas-project-v1-ListEnvironmentsRequest) | [ListEnvironmentsResponse](#paas-project-v1-ListEnvironmentsResponse) |  |
| UpdateEnvironment | [UpdateEnvironmentRequest](#paas-project-v1-UpdateEnvironmentRequest) | [Environment](#paas-project-v1-Environment) |  |
| DeleteEnvironment | [DeleteEnvironmentRequest](#paas-project-v1-DeleteEnvironmentRequest) | [DeleteEnvironmentResponse](#paas-project-v1-DeleteEnvironmentResponse) |  |
| CreateTask | [CreateTaskRequest](#paas-project-v1-CreateTaskRequest) | [Task](#paas-project-v1-Task) |  |
| GetTask | [GetTaskRequest](#paas-project-v1-GetTaskRequest) | [Task](#paas-project-v1-Task) |  |
| ListTasks | [ListTasksRequest](#paas-project-v1-ListTasksRequest) | [ListTasksResponse](#paas-project-v1-ListTasksResponse) |  |
| ExtendTask | [ExtendTaskRequest](#paas-project-v1-ExtendTaskRequest) | [Task](#paas-project-v1-Task) |  |
| CloseTask | [CloseTaskRequest](#paas-project-v1-CloseTaskRequest) | [Task](#paas-project-v1-Task) |  |
| EnableService | [EnableServiceRequest](#paas-project-v1-EnableServiceRequest) | [EnableServiceResponse](#paas-project-v1-EnableServiceResponse) | Calls ServiceOperatorService.OnProjectServiceEnabled of the target service to prompt the service to obtain its own self-declared RoleBinding. On failure, the enablement record is removed as compensation (the same &#34;grant immediately, roll back on failure&#34; pattern as CreateProject in project_service.go). |
| DisableService | [DisableServiceRequest](#paas-project-v1-DisableServiceRequest) | [DisableServiceResponse](#paas-project-v1-DisableServiceResponse) | Only deletes the enablement record. Granted RoleBindings are not revoked automatically (compatible with Google Cloud). It is a destructive operation, but not an irreversible deletion of data (the RoleBinding remains), so unlike other Delete operations it is not marked destructive. |
| ListEnabledServices | [ListEnabledServicesRequest](#paas-project-v1-ListEnabledServicesRequest) | [ListEnabledServicesResponse](#paas-project-v1-ListEnabledServicesResponse) |  |
| ListAvailableServices | [ListAvailableServicesRequest](#paas-project-v1-ListAvailableServicesRequest) | [ListAvailableServicesResponse](#paas-project-v1-ListAvailableServicesResponse) | Returns the registered services that a Project can enable by itself (OPT_IN), with each service&#39;s self-declaration (description and dependencies) as it is. A tenant-facing filtered view based on IAM&#39;s registry (which is for Operators); it does not include internal endpoints and the like. |

 



<a name="paas_pubsub_v1_pubsub-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/pubsub/v1/pubsub.proto



<a name="paas-pubsub-v1-CreateSubscriptionRequest"></a>

### CreateSubscriptionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| topic_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| ack_wait_seconds | [int64](#int64) |  |  |
| max_deliver | [int32](#int32) |  |  |
| start_from | [StartFrom](#paas-pubsub-v1-StartFrom) |  |  |
| labels | [CreateSubscriptionRequest.LabelsEntry](#paas-pubsub-v1-CreateSubscriptionRequest-LabelsEntry) | repeated |  |
| task_id | [string](#string) |  |  |






<a name="paas-pubsub-v1-CreateSubscriptionRequest-LabelsEntry"></a>

### CreateSubscriptionRequest.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-pubsub-v1-CreateTopicRequest"></a>

### CreateTopicRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| retention_seconds | [int64](#int64) |  |  |
| max_bytes | [int64](#int64) |  |  |
| max_msg_bytes | [int64](#int64) |  |  |
| labels | [CreateTopicRequest.LabelsEntry](#paas-pubsub-v1-CreateTopicRequest-LabelsEntry) | repeated |  |
| task_id | [string](#string) |  |  |






<a name="paas-pubsub-v1-CreateTopicRequest-LabelsEntry"></a>

### CreateTopicRequest.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-pubsub-v1-DeleteSubscriptionRequest"></a>

### DeleteSubscriptionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| subscription_id | [string](#string) |  |  |






<a name="paas-pubsub-v1-DeleteSubscriptionResponse"></a>

### DeleteSubscriptionResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| subscription | [Subscription](#paas-pubsub-v1-Subscription) |  |  |






<a name="paas-pubsub-v1-DeleteTopicRequest"></a>

### DeleteTopicRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| topic_id | [string](#string) |  |  |






<a name="paas-pubsub-v1-DeleteTopicResponse"></a>

### DeleteTopicResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| topic | [Topic](#paas-pubsub-v1-Topic) |  |  |






<a name="paas-pubsub-v1-GetLimitsRequest"></a>

### GetLimitsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-pubsub-v1-GetLimitsResponse"></a>

### GetLimitsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| limits | [paas.common.v1.ResourceLimit](#paas-common-v1-ResourceLimit) | repeated | &#34;topics&#34; and &#34;subscriptions&#34;. |






<a name="paas-pubsub-v1-GetSubscriptionRequest"></a>

### GetSubscriptionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| subscription_id | [string](#string) |  |  |






<a name="paas-pubsub-v1-GetTopicRequest"></a>

### GetTopicRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| topic_id | [string](#string) |  |  |






<a name="paas-pubsub-v1-GetUsageRequest"></a>

### GetUsageRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-pubsub-v1-GetUsageResponse"></a>

### GetUsageResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| retained_bytes | [int64](#int64) |  |  |
| retained_messages | [int64](#int64) |  |  |
| connections | [int32](#int32) |  |  |
| sample_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-pubsub-v1-IssueCredentialsRequest"></a>

### IssueCredentialsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| role | [CredentialRole](#paas-pubsub-v1-CredentialRole) |  |  |
| topic_id | [string](#string) |  |  |
| subscription_id | [string](#string) |  |  |
| user_public_key | [string](#string) |  |  |
| ttl_seconds | [int64](#int64) |  |  |






<a name="paas-pubsub-v1-IssueCredentialsResponse"></a>

### IssueCredentialsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| user_jwt | [string](#string) |  | Signed NATS user JWT. Use it by signing the nonce with the private key of user_public_key at connect time. |
| server_url | [string](#string) |  | NATS endpoint (public route; TLS-first). |
| expire_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-pubsub-v1-ListSubscriptionsRequest"></a>

### ListSubscriptionsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| topic_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |
| name | [string](#string) |  |  |






<a name="paas-pubsub-v1-ListSubscriptionsResponse"></a>

### ListSubscriptionsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| subscriptions | [Subscription](#paas-pubsub-v1-Subscription) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-pubsub-v1-ListTopicsRequest"></a>

### ListTopicsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |
| name | [string](#string) |  |  |






<a name="paas-pubsub-v1-ListTopicsResponse"></a>

### ListTopicsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| topics | [Topic](#paas-pubsub-v1-Topic) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-pubsub-v1-PeekMessagesRequest"></a>

### PeekMessagesRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| topic_id | [string](#string) |  |  |
| subscription_id | [string](#string) |  |  |
| start_sequence | [uint64](#uint64) |  |  |
| limit | [int32](#int32) |  |  |






<a name="paas-pubsub-v1-PeekMessagesResponse"></a>

### PeekMessagesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| messages | [TopicMessage](#paas-pubsub-v1-TopicMessage) | repeated |  |
| ack_floor_sequence | [uint64](#uint64) |  | When subscription_id is given, the stream sequence up to which that Subscription has completed acks (0 if unspecified or nothing acked). |






<a name="paas-pubsub-v1-PublishMessageRequest"></a>

### PublishMessageRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| topic_id | [string](#string) |  |  |
| data | [bytes](#bytes) |  |  |
| headers | [PublishMessageRequest.HeadersEntry](#paas-pubsub-v1-PublishMessageRequest-HeadersEntry) | repeated | Names starting with &#34;Nats-&#34; are reserved. Up to 16. |
| request_id | [string](#string) |  |  |






<a name="paas-pubsub-v1-PublishMessageRequest-HeadersEntry"></a>

### PublishMessageRequest.HeadersEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-pubsub-v1-PublishMessageResponse"></a>

### PublishMessageResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| sequence | [uint64](#uint64) |  | Sequence number on the Topic&#39;s stream. |






<a name="paas-pubsub-v1-RevokeCredentialsRequest"></a>

### RevokeCredentialsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| user_public_key | [string](#string) |  |  |






<a name="paas-pubsub-v1-RevokeCredentialsResponse"></a>

### RevokeCredentialsResponse







<a name="paas-pubsub-v1-Subscription"></a>

### Subscription



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| subscription_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| topic_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| ack_wait_seconds | [int64](#int64) |  |  |
| max_deliver | [int32](#int32) |  |  |
| start_from | [StartFrom](#paas-pubsub-v1-StartFrom) |  |  |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | Same mapping as Topic.status (ADR-0136). |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| etag | [string](#string) |  | Opaque string. Required in resource.etag of UpdateSubscription, which fails with ABORTED if the resource changed since it was read. |
| labels | [Subscription.LabelsEntry](#paas-pubsub-v1-Subscription-LabelsEntry) | repeated | ADR-0130 Decision 16. Holds only the reserved key paas.dev/managed-by. |
| task_id | [string](#string) |  | task_id is the Task that deletes this when it closes (ADR-0157). |






<a name="paas-pubsub-v1-Subscription-LabelsEntry"></a>

### Subscription.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-pubsub-v1-Topic"></a>

### Topic



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| topic_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| name | [string](#string) |  | Lowercase alphanumerics and hyphens. Validated strictly because it is embedded in the subject. |
| retention_seconds | [int64](#int64) |  |  |
| max_bytes | [int64](#int64) |  |  |
| max_msg_bytes | [int64](#int64) |  |  |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | PENDING reports IN_PROGRESS (reason Pending, or Retrying once the convergence loop has failed), ACTIVE AVAILABLE, DELETING and DELETED the same (ADR-0136). |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| etag | [string](#string) |  | Opaque string. Required in resource.etag of UpdateTopic, which fails with ABORTED if the resource changed since it was read. |
| labels | [Topic.LabelsEntry](#paas-pubsub-v1-Topic-LabelsEntry) | repeated | ADR-0130 Decision 16. Holds only the reserved key paas.dev/managed-by. |
| task_id | [string](#string) |  | task_id is the Task that deletes this when it closes (ADR-0157). |






<a name="paas-pubsub-v1-Topic-LabelsEntry"></a>

### Topic.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-pubsub-v1-TopicMessage"></a>

### TopicMessage



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| sequence | [uint64](#uint64) |  |  |
| data | [bytes](#bytes) |  |  |
| headers | [TopicMessage.HeadersEntry](#paas-pubsub-v1-TopicMessage-HeadersEntry) | repeated |  |
| publish_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-pubsub-v1-TopicMessage-HeadersEntry"></a>

### TopicMessage.HeadersEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-pubsub-v1-UpdateSubscriptionRequest"></a>

### UpdateSubscriptionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| subscription_id | [string](#string) |  |  |
| resource | [Subscription](#paas-pubsub-v1-Subscription) |  |  |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |






<a name="paas-pubsub-v1-UpdateTopicRequest"></a>

### UpdateTopicRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| topic_id | [string](#string) |  |  |
| resource | [Topic](#paas-pubsub-v1-Topic) |  |  |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |





 


<a name="paas-pubsub-v1-CredentialRole"></a>

### CredentialRole


| Name | Number | Description |
| ---- | ------ | ----------- |
| CREDENTIAL_ROLE_UNSPECIFIED | 0 |  |
| CREDENTIAL_ROLE_PUBLISHER | 1 | Can only publish to one Topic. |
| CREDENTIAL_ROLE_SUBSCRIBER | 2 | Can only consume (fetch and ack) from one Subscription. |



<a name="paas-pubsub-v1-StartFrom"></a>

### StartFrom


| Name | Number | Description |
| ---- | ------ | ----------- |
| START_FROM_UNSPECIFIED | 0 |  |
| START_FROM_ALL | 1 | Delivers from the first message retained in the Topic (deliver_policy: all). |
| START_FROM_NEW | 2 | Delivers only messages published after the Subscription was created (deliver_policy: new). |


 

 


<a name="paas-pubsub-v1-PubSubService"></a>

### PubSubService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateTopic | [CreateTopicRequest](#paas-pubsub-v1-CreateTopicRequest) | [Topic](#paas-pubsub-v1-Topic) |  |
| GetTopic | [GetTopicRequest](#paas-pubsub-v1-GetTopicRequest) | [Topic](#paas-pubsub-v1-Topic) |  |
| ListTopics | [ListTopicsRequest](#paas-pubsub-v1-ListTopicsRequest) | [ListTopicsResponse](#paas-pubsub-v1-ListTopicsResponse) |  |
| UpdateTopic | [UpdateTopicRequest](#paas-pubsub-v1-UpdateTopicRequest) | [Topic](#paas-pubsub-v1-Topic) |  |
| DeleteTopic | [DeleteTopicRequest](#paas-pubsub-v1-DeleteTopicRequest) | [DeleteTopicResponse](#paas-pubsub-v1-DeleteTopicResponse) |  |
| CreateSubscription | [CreateSubscriptionRequest](#paas-pubsub-v1-CreateSubscriptionRequest) | [Subscription](#paas-pubsub-v1-Subscription) |  |
| GetSubscription | [GetSubscriptionRequest](#paas-pubsub-v1-GetSubscriptionRequest) | [Subscription](#paas-pubsub-v1-Subscription) |  |
| ListSubscriptions | [ListSubscriptionsRequest](#paas-pubsub-v1-ListSubscriptionsRequest) | [ListSubscriptionsResponse](#paas-pubsub-v1-ListSubscriptionsResponse) |  |
| UpdateSubscription | [UpdateSubscriptionRequest](#paas-pubsub-v1-UpdateSubscriptionRequest) | [Subscription](#paas-pubsub-v1-Subscription) |  |
| DeleteSubscription | [DeleteSubscriptionRequest](#paas-pubsub-v1-DeleteSubscriptionRequest) | [DeleteSubscriptionResponse](#paas-pubsub-v1-DeleteSubscriptionResponse) |  |
| IssueCredentials | [IssueCredentialsRequest](#paas-pubsub-v1-IssueCredentialsRequest) | [IssueCredentialsResponse](#paas-pubsub-v1-IssueCredentialsResponse) |  |
| RevokeCredentials | [RevokeCredentialsRequest](#paas-pubsub-v1-RevokeCredentialsRequest) | [RevokeCredentialsResponse](#paas-pubsub-v1-RevokeCredentialsResponse) |  |
| GetUsage | [GetUsageRequest](#paas-pubsub-v1-GetUsageRequest) | [GetUsageResponse](#paas-pubsub-v1-GetUsageResponse) |  |
| GetLimits | [GetLimitsRequest](#paas-pubsub-v1-GetLimitsRequest) | [GetLimitsResponse](#paas-pubsub-v1-GetLimitsResponse) |  |
| PublishMessage | [PublishMessageRequest](#paas-pubsub-v1-PublishMessageRequest) | [PublishMessageResponse](#paas-pubsub-v1-PublishMessageResponse) | For the data plane, direct NATS connection (ADR-0046) is the proper way. The following two are alternatives through the management API for checking connectivity from the Console or CLI: send one message to a Topic, or peek at the retained messages, without issuing credentials. |
| PeekMessages | [PeekMessagesRequest](#paas-pubsub-v1-PeekMessagesRequest) | [PeekMessagesResponse](#paas-pubsub-v1-PeekMessagesResponse) |  |

 



<a name="paas_registry_v1_registry-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/registry/v1/registry.proto



<a name="paas-registry-v1-DeleteRepositoryRequest"></a>

### DeleteRepositoryRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| repository_name | [string](#string) |  |  |






<a name="paas-registry-v1-DeleteRepositoryResponse"></a>

### DeleteRepositoryResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| deleted_tag_count | [int32](#int32) |  |  |






<a name="paas-registry-v1-DeleteTagRequest"></a>

### DeleteTagRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| repository_name | [string](#string) |  |  |
| tag_name | [string](#string) |  |  |






<a name="paas-registry-v1-DeleteTagResponse"></a>

### DeleteTagResponse







<a name="paas-registry-v1-ListRepositoriesRequest"></a>

### ListRepositoriesRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-registry-v1-ListRepositoriesResponse"></a>

### ListRepositoriesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| repositories | [string](#string) | repeated | Name relative to the Project (without `&lt;project_id&gt;/`). Ascending by name. |
| next_page_token | [string](#string) |  |  |






<a name="paas-registry-v1-ListTagsRequest"></a>

### ListTagsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| repository_name | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-registry-v1-ListTagsResponse"></a>

### ListTagsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| tags | [string](#string) | repeated |  |
| next_page_token | [string](#string) |  |  |





 

 

 


<a name="paas-registry-v1-RegistryService"></a>

### RegistryService
container-registry-design.md chapter 4, ADR-0073. Management API for repositories and tags. zot
itself is the source of truth for the contents, and registry-admin calls the Registry v2 API with
short-lived tokens it signs itself. Authorization is decided on the request&#39;s project_id (listing
is registry.repositories.read, deletion is registry.repositories.delete). docker push/pull goes
through the token endpoint (/token), not through this API.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListRepositories | [ListRepositoriesRequest](#paas-registry-v1-ListRepositoriesRequest) | [ListRepositoriesResponse](#paas-registry-v1-ListRepositoriesResponse) |  |
| ListTags | [ListTagsRequest](#paas-registry-v1-ListTagsRequest) | [ListTagsResponse](#paas-registry-v1-ListTagsResponse) |  |
| DeleteRepository | [DeleteRepositoryRequest](#paas-registry-v1-DeleteRepositoryRequest) | [DeleteRepositoryResponse](#paas-registry-v1-DeleteRepositoryResponse) |  |
| DeleteTag | [DeleteTagRequest](#paas-registry-v1-DeleteTagRequest) | [DeleteTagResponse](#paas-registry-v1-DeleteTagResponse) |  |

 



<a name="paas_release_v1_release-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/release/v1/release.proto



<a name="paas-release-v1-CanaryStep"></a>

### CanaryStep



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| weight | [int32](#int32) |  |  |






<a name="paas-release-v1-Container"></a>

### Container



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| port | [int32](#int32) |  |  |
| command | [string](#string) | repeated |  |
| args | [string](#string) | repeated |  |
| env | [EnvVar](#paas-release-v1-EnvVar) | repeated |  |
| readiness_probe | [Probe](#paas-release-v1-Probe) |  |  |
| liveness_probe | [Probe](#paas-release-v1-Probe) |  |  |






<a name="paas-release-v1-CreateReleaseRequest"></a>

### CreateReleaseRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |
| build_id | [string](#string) |  |  |
| config_ref | [string](#string) |  |  |
| container | [Container](#paas-release-v1-Container) |  |  |
| rollout_strategy | [RolloutStrategy](#paas-release-v1-RolloutStrategy) |  |  |
| request_id | [string](#string) |  |  |






<a name="paas-release-v1-EnvVar"></a>

### EnvVar



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-release-v1-GetReleaseRequest"></a>

### GetReleaseRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| release_id | [string](#string) |  |  |






<a name="paas-release-v1-ListReleasesRequest"></a>

### ListReleasesRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-release-v1-ListReleasesResponse"></a>

### ListReleasesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| releases | [Release](#paas-release-v1-Release) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-release-v1-Probe"></a>

### Probe



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| type | [ProbeType](#paas-release-v1-ProbeType) |  |  |
| path | [string](#string) |  |  |
| command | [string](#string) | repeated |  |
| initial_delay_seconds | [int32](#int32) |  |  |
| period_seconds | [int32](#int32) |  |  |
| failure_threshold | [int32](#int32) |  |  |






<a name="paas-release-v1-PromoteReleaseRequest"></a>

### PromoteReleaseRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| release_id | [string](#string) |  |  |






<a name="paas-release-v1-Release"></a>

### Release



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| release_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |
| build_id | [string](#string) |  |  |
| config_ref | [string](#string) |  |  |
| container | [Container](#paas-release-v1-Container) |  |  |
| rollout_strategy | [RolloutStrategy](#paas-release-v1-RolloutStrategy) |  |  |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | PENDING reports IN_PROGRESS/AwaitingPromotion, ROLLING_OUT IN_PROGRESS/RollingOut, ACTIVE AVAILABLE, SUPERSEDED STOPPED/Superseded (ADR-0136). |
| traffic_percentage | [int32](#int32) |  |  |
| conditions | [ReleaseCondition](#paas-release-v1-ReleaseCondition) | repeated |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-release-v1-ReleaseCondition"></a>

### ReleaseCondition



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| type | [string](#string) |  |  |
| status | [string](#string) |  |  |
| reason | [string](#string) |  |  |
| message | [string](#string) |  |  |






<a name="paas-release-v1-RollbackReleaseRequest"></a>

### RollbackReleaseRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| release_id | [string](#string) |  |  |






<a name="paas-release-v1-RolloutAnalysis"></a>

### RolloutAnalysis



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| enabled | [bool](#bool) |  |  |
| profile | [string](#string) |  |  |






<a name="paas-release-v1-RolloutStrategy"></a>

### RolloutStrategy



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| type | [RolloutType](#paas-release-v1-RolloutType) |  |  |
| canary_steps | [CanaryStep](#paas-release-v1-CanaryStep) | repeated |  |
| analysis | [RolloutAnalysis](#paas-release-v1-RolloutAnalysis) |  |  |





 


<a name="paas-release-v1-ProbeType"></a>

### ProbeType


| Name | Number | Description |
| ---- | ------ | ----------- |
| PROBE_TYPE_UNSPECIFIED | 0 |  |
| PROBE_TYPE_HTTP | 1 |  |
| PROBE_TYPE_TCP | 2 |  |
| PROBE_TYPE_EXEC | 3 |  |



<a name="paas-release-v1-RolloutType"></a>

### RolloutType


| Name | Number | Description |
| ---- | ------ | ----------- |
| ROLLOUT_TYPE_UNSPECIFIED | 0 |  |
| ROLLOUT_TYPE_ROLLING_UPDATE | 1 |  |
| ROLLOUT_TYPE_CANARY | 2 |  |


 

 


<a name="paas-release-v1-ReleaseService"></a>

### ReleaseService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateRelease | [CreateReleaseRequest](#paas-release-v1-CreateReleaseRequest) | [Release](#paas-release-v1-Release) |  |
| GetRelease | [GetReleaseRequest](#paas-release-v1-GetReleaseRequest) | [Release](#paas-release-v1-Release) |  |
| ListReleases | [ListReleasesRequest](#paas-release-v1-ListReleasesRequest) | [ListReleasesResponse](#paas-release-v1-ListReleasesResponse) |  |
| PromoteRelease | [PromoteReleaseRequest](#paas-release-v1-PromoteReleaseRequest) | [Release](#paas-release-v1-Release) |  |
| RollbackRelease | [RollbackReleaseRequest](#paas-release-v1-RollbackReleaseRequest) | [Release](#paas-release-v1-Release) |  |

 



<a name="paas_routing_v1_routing-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/routing/v1/routing.proto



<a name="paas-routing-v1-CreateCustomDomainRequest"></a>

### CreateCustomDomainRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |
| function_id | [string](#string) |  |  |
| hostname | [string](#string) |  |  |
| labels | [CreateCustomDomainRequest.LabelsEntry](#paas-routing-v1-CreateCustomDomainRequest-LabelsEntry) | repeated |  |
| task_id | [string](#string) |  |  |






<a name="paas-routing-v1-CreateCustomDomainRequest-LabelsEntry"></a>

### CreateCustomDomainRequest.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-routing-v1-CustomDomain"></a>

### CustomDomain



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| custom_domain_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |
| function_id | [string](#string) |  |  |
| hostname | [string](#string) |  |  |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | phase and reason (ADR-0136): PendingDNS (waiting for DNS verification; the hostname is not reserved) and Provisioning (verified; waiting for the certificate and route) are IN_PROGRESS; Active is AVAILABLE; DNSMisconfigured (still served, but the periodic re-check no longer matches) and Failed are FAILED, with the cause in message; Expired (not verified within 7 days) and Released are STOPPED; Deleting is DELETING. |
| dns_records | [DnsRecord](#paas-routing-v1-DnsRecord) | repeated |  |
| last_check | [DomainCheck](#paas-routing-v1-DomainCheck) |  |  |
| certificate_expire_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Only after the certificate is issued. |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| verify_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| labels | [CustomDomain.LabelsEntry](#paas-routing-v1-CustomDomain-LabelsEntry) | repeated | ADR-0130 Decision 16. Holds only the reserved key paas.dev/managed-by. |
| etag | [string](#string) |  | Opaque string. Required in resource.etag of UpdateCustomDomain, which fails with ABORTED if a changeable field has changed since it was read. |
| task_id | [string](#string) |  | task_id is the Task that deletes this when it closes (ADR-0157). |






<a name="paas-routing-v1-CustomDomain-LabelsEntry"></a>

### CustomDomain.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-routing-v1-DeleteCustomDomainRequest"></a>

### DeleteCustomDomainRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| custom_domain_id | [string](#string) |  |  |






<a name="paas-routing-v1-DeleteCustomDomainResponse"></a>

### DeleteCustomDomainResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| custom_domain | [CustomDomain](#paas-routing-v1-CustomDomain) |  |  |






<a name="paas-routing-v1-DnsRecord"></a>

### DnsRecord
One record that the user should set in their DNS.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| type | [string](#string) |  | &#34;TXT&#34; / &#34;CNAME&#34; / &#34;A&#34; |
| name | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-routing-v1-DomainCheck"></a>

### DomainCheck
Result of the most recent DNS check. Raw DNS response data is not included (to avoid leaking other people&#39;s zone information).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| txt_ok | [bool](#bool) |  |  |
| target_ok | [bool](#bool) |  |  |
| caa_warning | [bool](#bool) |  | true only if CAA does not allow the platform&#39;s issuer (warning). |
| check_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-routing-v1-GetCustomDomainRequest"></a>

### GetCustomDomainRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| custom_domain_id | [string](#string) |  |  |






<a name="paas-routing-v1-GetLimitsRequest"></a>

### GetLimitsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-routing-v1-GetLimitsResponse"></a>

### GetLimitsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| limits | [paas.common.v1.ResourceLimit](#paas-common-v1-ResourceLimit) | repeated | &#34;custom_domains&#34;. |






<a name="paas-routing-v1-ListCustomDomainsRequest"></a>

### ListCustomDomainsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |
| function_id | [string](#string) |  |  |
| hostname | [string](#string) |  |  |






<a name="paas-routing-v1-ListCustomDomainsResponse"></a>

### ListCustomDomainsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| custom_domains | [CustomDomain](#paas-routing-v1-CustomDomain) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-routing-v1-UpdateCustomDomainRequest"></a>

### UpdateCustomDomainRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| custom_domain_id | [string](#string) |  |  |
| resource | [CustomDomain](#paas-routing-v1-CustomDomain) |  |  |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |






<a name="paas-routing-v1-VerifyCustomDomainRequest"></a>

### VerifyCustomDomainRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| custom_domain_id | [string](#string) |  |  |





 

 

 


<a name="paas-routing-v1-RoutingService"></a>

### RoutingService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateCustomDomain | [CreateCustomDomainRequest](#paas-routing-v1-CreateCustomDomainRequest) | [CustomDomain](#paas-routing-v1-CustomDomain) |  |
| GetCustomDomain | [GetCustomDomainRequest](#paas-routing-v1-GetCustomDomainRequest) | [CustomDomain](#paas-routing-v1-CustomDomain) |  |
| ListCustomDomains | [ListCustomDomainsRequest](#paas-routing-v1-ListCustomDomainsRequest) | [ListCustomDomainsResponse](#paas-routing-v1-ListCustomDomainsResponse) |  |
| VerifyCustomDomain | [VerifyCustomDomainRequest](#paas-routing-v1-VerifyCustomDomainRequest) | [CustomDomain](#paas-routing-v1-CustomDomain) |  |
| UpdateCustomDomain | [UpdateCustomDomainRequest](#paas-routing-v1-UpdateCustomDomainRequest) | [CustomDomain](#paas-routing-v1-CustomDomain) |  |
| DeleteCustomDomain | [DeleteCustomDomainRequest](#paas-routing-v1-DeleteCustomDomainRequest) | [DeleteCustomDomainResponse](#paas-routing-v1-DeleteCustomDomainResponse) |  |
| GetLimits | [GetLimitsRequest](#paas-routing-v1-GetLimitsRequest) | [GetLimitsResponse](#paas-routing-v1-GetLimitsResponse) |  |

 



<a name="paas_secret_v1_secret-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/secret/v1/secret.proto



<a name="paas-secret-v1-AccessSecretVersionRequest"></a>

### AccessSecretVersionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| secret_name | [string](#string) |  | Name of the Secret (not the ID). So that a workload can write it in its configuration. |
| version | [int32](#int32) |  | Omitted (0) means latest = the highest version number among ENABLED ones. |






<a name="paas-secret-v1-AccessSecretVersionResponse"></a>

### AccessSecretVersionResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| data | [bytes](#bytes) |  |  |
| version | [int32](#int32) |  | Version number actually returned. |
| secret_id | [string](#string) |  |  |






<a name="paas-secret-v1-AddSecretVersionRequest"></a>

### AddSecretVersionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| secret_id | [string](#string) |  |  |
| data | [bytes](#bytes) |  | 1 to 65,536 bytes. |






<a name="paas-secret-v1-CreateSecretRequest"></a>

### CreateSecretRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| description | [string](#string) |  | Up to 1024 bytes. |
| labels | [CreateSecretRequest.LabelsEntry](#paas-secret-v1-CreateSecretRequest-LabelsEntry) | repeated |  |
| task_id | [string](#string) |  |  |






<a name="paas-secret-v1-CreateSecretRequest-LabelsEntry"></a>

### CreateSecretRequest.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-secret-v1-DeleteSecretRequest"></a>

### DeleteSecretRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| secret_id | [string](#string) |  |  |






<a name="paas-secret-v1-DeleteSecretResponse"></a>

### DeleteSecretResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| secret | [Secret](#paas-secret-v1-Secret) |  |  |






<a name="paas-secret-v1-DestroySecretVersionRequest"></a>

### DestroySecretVersionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| secret_id | [string](#string) |  |  |
| version | [int32](#int32) |  |  |






<a name="paas-secret-v1-DisableSecretVersionRequest"></a>

### DisableSecretVersionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| secret_id | [string](#string) |  |  |
| version | [int32](#int32) |  |  |






<a name="paas-secret-v1-EnableSecretVersionRequest"></a>

### EnableSecretVersionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| secret_id | [string](#string) |  |  |
| version | [int32](#int32) |  |  |






<a name="paas-secret-v1-GetSecretRequest"></a>

### GetSecretRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| secret_id | [string](#string) |  |  |






<a name="paas-secret-v1-ListSecretVersionsRequest"></a>

### ListSecretVersionsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| secret_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-secret-v1-ListSecretVersionsResponse"></a>

### ListSecretVersionsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| versions | [SecretVersion](#paas-secret-v1-SecretVersion) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-secret-v1-ListSecretsRequest"></a>

### ListSecretsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| show_deleted | [bool](#bool) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-secret-v1-ListSecretsResponse"></a>

### ListSecretsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| secrets | [Secret](#paas-secret-v1-Secret) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-secret-v1-RestoreSecretRequest"></a>

### RestoreSecretRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| secret_id | [string](#string) |  |  |






<a name="paas-secret-v1-Secret"></a>

### Secret



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| secret_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| name | [string](#string) |  | Name unique within the Project (DNS-1035 label, up to 40 characters). It cannot be changed after creation. |
| description | [string](#string) |  |  |
| labels | [Secret.LabelsEntry](#paas-secret-v1-Secret-LabelsEntry) | repeated |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| update_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| delete_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Only when deleted. It can no longer be restored after purge_time. |
| purge_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| etag | [string](#string) |  | Opaque version. When passed to UpdateSecret, it fails with ABORTED if the resource changed since it was read. Required by UpdateSecret. |
| task_id | [string](#string) |  | task_id is the Task that deletes this when it closes (ADR-0157). |






<a name="paas-secret-v1-Secret-LabelsEntry"></a>

### Secret.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-secret-v1-SecretVersion"></a>

### SecretVersion



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| secret_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| version | [int32](#int32) |  |  |
| state | [SecretVersionState](#paas-secret-v1-SecretVersionState) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| destroy_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-secret-v1-UpdateSecretRequest"></a>

### UpdateSecretRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| secret_id | [string](#string) |  |  |
| resource | [Secret](#paas-secret-v1-Secret) |  |  |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |





 


<a name="paas-secret-v1-SecretVersionState"></a>

### SecretVersionState


| Name | Number | Description |
| ---- | ------ | ----------- |
| SECRET_VERSION_STATE_UNSPECIFIED | 0 |  |
| SECRET_VERSION_STATE_ENABLED | 1 |  |
| SECRET_VERSION_STATE_DISABLED | 2 |  |
| SECRET_VERSION_STATE_DESTROYED | 3 | State in which the ciphertext has been erased. Irreversible. |


 

 


<a name="paas-secret-v1-SecretService"></a>

### SecretService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateSecret | [CreateSecretRequest](#paas-secret-v1-CreateSecretRequest) | [Secret](#paas-secret-v1-Secret) |  |
| GetSecret | [GetSecretRequest](#paas-secret-v1-GetSecretRequest) | [Secret](#paas-secret-v1-Secret) |  |
| ListSecrets | [ListSecretsRequest](#paas-secret-v1-ListSecretsRequest) | [ListSecretsResponse](#paas-secret-v1-ListSecretsResponse) |  |
| UpdateSecret | [UpdateSecretRequest](#paas-secret-v1-UpdateSecretRequest) | [Secret](#paas-secret-v1-Secret) | UpdateSecret changes only the fields named in update_mask: description, labels. |
| DeleteSecret | [DeleteSecretRequest](#paas-secret-v1-DeleteSecretRequest) | [DeleteSecretResponse](#paas-secret-v1-DeleteSecretResponse) | DeleteSecret soft-deletes: the Secret can be restored until purge_time. |
| RestoreSecret | [RestoreSecretRequest](#paas-secret-v1-RestoreSecretRequest) | [Secret](#paas-secret-v1-Secret) |  |
| AddSecretVersion | [AddSecretVersionRequest](#paas-secret-v1-AddSecretVersionRequest) | [SecretVersion](#paas-secret-v1-SecretVersion) | AddSecretVersion stores a new value. It is not idempotent: a retry adds another version. Deliberately not an MCP tool. |
| ListSecretVersions | [ListSecretVersionsRequest](#paas-secret-v1-ListSecretVersionsRequest) | [ListSecretVersionsResponse](#paas-secret-v1-ListSecretVersionsResponse) |  |
| EnableSecretVersion | [EnableSecretVersionRequest](#paas-secret-v1-EnableSecretVersionRequest) | [SecretVersion](#paas-secret-v1-SecretVersion) |  |
| DisableSecretVersion | [DisableSecretVersionRequest](#paas-secret-v1-DisableSecretVersionRequest) | [SecretVersion](#paas-secret-v1-SecretVersion) |  |
| DestroySecretVersion | [DestroySecretVersionRequest](#paas-secret-v1-DestroySecretVersionRequest) | [SecretVersion](#paas-secret-v1-SecretVersion) | DestroySecretVersion erases the value permanently. |
| AccessSecretVersion | [AccessSecretVersionRequest](#paas-secret-v1-AccessSecretVersionRequest) | [AccessSecretVersionResponse](#paas-secret-v1-AccessSecretVersionResponse) | AccessSecretVersion is the only RPC that returns a value. It needs secret.versions.access, is rate limited per principal and every success is audited. Deliberately not an MCP tool. |

 



<a name="paas_storage_v1_storage-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/storage/v1/storage.proto



<a name="paas-storage-v1-Bucket"></a>

### Bucket



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| environment_ref | [string](#string) |  | Optional. Only metadata indicating the Environment that uses it (does not affect the lifecycle). |
| physical_name | [string](#string) |  | Name of the actual bucket on SeaweedFS. Empty until storage-controller creates it. |
| versioning_enabled | [bool](#bool) |  |  |
| delete_request_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Time logical deletion was requested. Active if unset. |
| conditions | [BucketCondition](#paas-storage-v1-BucketCondition) | repeated |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | Derived from conditions (ADR-0136). |
| labels | [Bucket.LabelsEntry](#paas-storage-v1-Bucket-LabelsEntry) | repeated | ADR-0130 Decision 16. Holds only the reserved key paas.dev/managed-by. |
| etag | [string](#string) |  | Opaque string. Required in resource.etag of UpdateBucket, which fails with ABORTED if a changeable field has changed since it was read. |
| task_id | [string](#string) |  | task_id is the Task that deletes this when it closes (ADR-0157). |






<a name="paas-storage-v1-Bucket-LabelsEntry"></a>

### Bucket.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-storage-v1-BucketCondition"></a>

### BucketCondition



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| type | [string](#string) |  |  |
| status | [string](#string) |  |  |
| reason | [string](#string) |  |  |
| message | [string](#string) |  |  |






<a name="paas-storage-v1-CreateBucketRequest"></a>

### CreateBucketRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| environment_ref | [string](#string) |  |  |
| labels | [CreateBucketRequest.LabelsEntry](#paas-storage-v1-CreateBucketRequest-LabelsEntry) | repeated |  |
| task_id | [string](#string) |  |  |






<a name="paas-storage-v1-CreateBucketRequest-LabelsEntry"></a>

### CreateBucketRequest.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-storage-v1-DeleteBucketRequest"></a>

### DeleteBucketRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| bucket_name | [string](#string) |  |  |






<a name="paas-storage-v1-DeleteBucketResponse"></a>

### DeleteBucketResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| bucket | [Bucket](#paas-storage-v1-Bucket) |  |  |






<a name="paas-storage-v1-GetBucketRequest"></a>

### GetBucketRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| bucket_name | [string](#string) |  |  |






<a name="paas-storage-v1-GetLimitsRequest"></a>

### GetLimitsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-storage-v1-GetLimitsResponse"></a>

### GetLimitsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| limits | [paas.common.v1.ResourceLimit](#paas-common-v1-ResourceLimit) | repeated | &#34;buckets&#34;. |






<a name="paas-storage-v1-GetObjectRequest"></a>

### GetObjectRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| bucket_name | [string](#string) |  |  |
| key | [string](#string) |  |  |






<a name="paas-storage-v1-GetObjectResponse"></a>

### GetObjectResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| object | [ObjectInfo](#paas-storage-v1-ObjectInfo) |  |  |
| content_type | [string](#string) |  |  |
| text | [string](#string) |  |  |
| data | [bytes](#bytes) |  |  |






<a name="paas-storage-v1-GetStorageCredentialsRequest"></a>

### GetStorageCredentialsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| bucket_name | [string](#string) |  |  |
| accesses | [DataAccess](#paas-storage-v1-DataAccess) | repeated |  |






<a name="paas-storage-v1-GetStorageCredentialsResponse"></a>

### GetStorageCredentialsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| access_key_id | [string](#string) |  |  |
| secret_access_key | [string](#string) |  |  |
| session_token | [string](#string) |  |  |
| expire_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| physical_bucket | [string](#string) |  | Name of the actual bucket for which the credentials are valid. |
| s3_endpoint | [string](#string) |  | S3-compatible endpoint to connect to with the credentials (a URL reachable by clients from outside, such as browsers, CLI and SDK). Empty if the server has no public endpoint configured, in which case the caller uses its own configuration. Credentials for system buckets (GetSystemBucketCredentials) also return the public endpoint; services inside the cluster connect using their own internal configuration. The public value is used for signing URLs handed outside the cluster (ADR-0164). |






<a name="paas-storage-v1-ListBucketsRequest"></a>

### ListBucketsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-storage-v1-ListBucketsResponse"></a>

### ListBucketsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| buckets | [Bucket](#paas-storage-v1-Bucket) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-storage-v1-ListObjectsRequest"></a>

### ListObjectsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| bucket_name | [string](#string) |  |  |
| prefix | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-storage-v1-ListObjectsResponse"></a>

### ListObjectsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| objects | [ObjectInfo](#paas-storage-v1-ObjectInfo) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-storage-v1-ObjectInfo"></a>

### ObjectInfo
ObjectInfo describes one object of a bucket.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| size | [int64](#int64) |  |  |
| update_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-storage-v1-PutObjectRequest"></a>

### PutObjectRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| bucket_name | [string](#string) |  |  |
| key | [string](#string) |  |  |
| text | [string](#string) |  |  |
| data | [bytes](#bytes) |  |  |
| content_type | [string](#string) |  |  |






<a name="paas-storage-v1-PutObjectResponse"></a>

### PutObjectResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| object | [ObjectInfo](#paas-storage-v1-ObjectInfo) |  |  |






<a name="paas-storage-v1-RestoreBucketRequest"></a>

### RestoreBucketRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| bucket_name | [string](#string) |  |  |






<a name="paas-storage-v1-UpdateBucketRequest"></a>

### UpdateBucketRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| bucket_name | [string](#string) |  |  |
| resource | [Bucket](#paas-storage-v1-Bucket) |  |  |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |





 


<a name="paas-storage-v1-DataAccess"></a>

### DataAccess


| Name | Number | Description |
| ---- | ------ | ----------- |
| DATA_ACCESS_UNSPECIFIED | 0 |  |
| DATA_ACCESS_READ | 1 |  |
| DATA_ACCESS_WRITE | 2 |  |
| DATA_ACCESS_DELETE | 3 | Includes permanent deletion of versions. Not granted implicitly by write. |


 

 


<a name="paas-storage-v1-StorageService"></a>

### StorageService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateBucket | [CreateBucketRequest](#paas-storage-v1-CreateBucketRequest) | [Bucket](#paas-storage-v1-Bucket) |  |
| GetBucket | [GetBucketRequest](#paas-storage-v1-GetBucketRequest) | [Bucket](#paas-storage-v1-Bucket) |  |
| ListBuckets | [ListBucketsRequest](#paas-storage-v1-ListBucketsRequest) | [ListBucketsResponse](#paas-storage-v1-ListBucketsResponse) |  |
| UpdateBucket | [UpdateBucketRequest](#paas-storage-v1-UpdateBucketRequest) | [Bucket](#paas-storage-v1-Bucket) |  |
| DeleteBucket | [DeleteBucketRequest](#paas-storage-v1-DeleteBucketRequest) | [DeleteBucketResponse](#paas-storage-v1-DeleteBucketResponse) |  |
| RestoreBucket | [RestoreBucketRequest](#paas-storage-v1-RestoreBucketRequest) | [Bucket](#paas-storage-v1-Bucket) |  |
| GetStorageCredentials | [GetStorageCredentialsRequest](#paas-storage-v1-GetStorageCredentialsRequest) | [GetStorageCredentialsResponse](#paas-storage-v1-GetStorageCredentialsResponse) |  |
| PutObject | [PutObjectRequest](#paas-storage-v1-PutObjectRequest) | [PutObjectResponse](#paas-storage-v1-PutObjectResponse) |  |
| GetObject | [GetObjectRequest](#paas-storage-v1-GetObjectRequest) | [GetObjectResponse](#paas-storage-v1-GetObjectResponse) |  |
| ListObjects | [ListObjectsRequest](#paas-storage-v1-ListObjectsRequest) | [ListObjectsResponse](#paas-storage-v1-ListObjectsResponse) |  |
| GetLimits | [GetLimitsRequest](#paas-storage-v1-GetLimitsRequest) | [GetLimitsResponse](#paas-storage-v1-GetLimitsResponse) |  |

 



<a name="paas_workloadobs_v1_workloadobs-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/workloadobs/v1/workloadobs.proto



<a name="paas-workloadobs-v1-GetWorkloadLogsRequest"></a>

### GetWorkloadLogsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| workload_kind | [WorkloadKind](#paas-workloadobs-v1-WorkloadKind) |  |  |
| workload_id | [string](#string) |  |  |
| start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | If omitted, goes back the default time span from now. Nothing before the retention period (default 7 days) is returned. |
| end_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Now if omitted. Ignored when follow is true. |
| limit | [int32](#int32) |  | Maximum number of lines to return. 0 means the server&#39;s default. Truncated if it exceeds the server&#39;s limit. |
| pod | [string](#string) |  | Exact match. All Pods if empty. |
| container | [string](#string) |  | Exact match. All containers if empty. |
| contains | [string](#string) |  | Substring of the log body (case sensitive). No filtering if empty. |
| follow | [bool](#bool) |  |  |
| min_level | [LogLevel](#paas-workloadobs-v1-LogLevel) |  | Returns only lines of this level or higher. No filtering if UNSPECIFIED. If specified, lines whose level cannot be read are not returned. |






<a name="paas-workloadobs-v1-GetWorkloadMetricsRequest"></a>

### GetWorkloadMetricsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| workload_kind | [WorkloadKind](#paas-workloadobs-v1-WorkloadKind) |  |  |
| workload_id | [string](#string) |  |  |
| metric | [WorkloadMetric](#paas-workloadobs-v1-WorkloadMetric) |  |  |
| start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| end_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| step_seconds | [int32](#int32) |  | Sample interval (seconds). The server decides the minimum (15 seconds). 0 means the server chooses from the range. |






<a name="paas-workloadobs-v1-GetWorkloadMetricsResponse"></a>

### GetWorkloadMetricsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| points | [MetricPoint](#paas-workloadobs-v1-MetricPoint) | repeated |  |






<a name="paas-workloadobs-v1-LogEntry"></a>

### LogEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| pod | [string](#string) |  |  |
| container | [string](#string) |  |  |
| message | [string](#string) |  |  |






<a name="paas-workloadobs-v1-MetricPoint"></a>

### MetricPoint



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| value | [double](#double) |  |  |






<a name="paas-workloadobs-v1-QueryWorkloadLogsRequest"></a>

### QueryWorkloadLogsRequest
GetWorkloadLogsRequest without follow. If end is omitted, up to now; if limit is exceeded,
returns the newer limit lines.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| workload_kind | [WorkloadKind](#paas-workloadobs-v1-WorkloadKind) |  |  |
| workload_id | [string](#string) |  |  |
| start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| end_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| limit | [int32](#int32) |  |  |
| pod | [string](#string) |  |  |
| container | [string](#string) |  |  |
| contains | [string](#string) |  |  |
| min_level | [LogLevel](#paas-workloadobs-v1-LogLevel) |  |  |






<a name="paas-workloadobs-v1-QueryWorkloadLogsResponse"></a>

### QueryWorkloadLogsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| entries | [LogEntry](#paas-workloadobs-v1-LogEntry) | repeated | Ascending by time. |





 


<a name="paas-workloadobs-v1-LogLevel"></a>

### LogLevel
The severity of a log line. The collector stores lines as they were written, so the
level is read from the text of each line: a level/severity/lvl field in JSON or
logfmt (also the numeric &#34;level&#34; of pino), or an upper-case word such as ERROR.

| Name | Number | Description |
| ---- | ------ | ----------- |
| LOG_LEVEL_UNSPECIFIED | 0 |  |
| LOG_LEVEL_INFO | 1 |  |
| LOG_LEVEL_WARN | 2 |  |
| LOG_LEVEL_ERROR | 3 |  |



<a name="paas-workloadobs-v1-WorkloadKind"></a>

### WorkloadKind
Kind of workload. Corresponds to the value of the label paas.dev/workload-kind.

| Name | Number | Description |
| ---- | ------ | ----------- |
| WORKLOAD_KIND_UNSPECIFIED | 0 |  |
| WORKLOAD_KIND_APPLICATION | 1 |  |
| WORKLOAD_KIND_FUNCTION | 2 | Function (FaaS). workload_id is the function_id. |
| WORKLOAD_KIND_JOB | 3 | ADR-0085. Only logs can be read. There is no fixed PromQL for metrics. |



<a name="paas-workloadobs-v1-WorkloadMetric"></a>

### WorkloadMetric


| Name | Number | Description |
| ---- | ------ | ----------- |
| WORKLOAD_METRIC_UNSPECIFIED | 0 |  |
| WORKLOAD_METRIC_REQUEST_RATE | 1 | Requests per second. |
| WORKLOAD_METRIC_ERROR_RATE | 2 | Ratio of 5xx (0 to 1). |
| WORKLOAD_METRIC_LATENCY_P50 | 3 | Latency quantiles in seconds. |
| WORKLOAD_METRIC_LATENCY_P95 | 4 |  |
| WORKLOAD_METRIC_LATENCY_P99 | 5 |  |
| WORKLOAD_METRIC_CPU_USAGE | 6 | Number of cores. Sum over the containers of the workload&#39;s Pods. |
| WORKLOAD_METRIC_MEMORY_USAGE | 7 | Number of bytes (working set). Sum over the containers of the workload&#39;s Pods. |
| WORKLOAD_METRIC_READY_REPLICAS | 8 |  |


 

 


<a name="paas-workloadobs-v1-WorkloadObservabilityService"></a>

### WorkloadObservabilityService
workload-observability-design.md, ADR-0079, ADR-0099. API to query runtime logs and metrics of
tenant workloads (Application, and Function in the future). It does not accept LogsQL or PromQL;
only the Namespace and workload labels are embedded into fixed server-side templates.
Authorization is decided on project_id (logs: workloadobs.logs.read; metrics:
workloadobs.metrics.read). The service verifies that environment_id belongs to that project.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| GetWorkloadLogs | [GetWorkloadLogsRequest](#paas-workloadobs-v1-GetWorkloadLogsRequest) | [LogEntry](#paas-workloadobs-v1-LogEntry) stream | Returns the logs of the given workload in ascending time order. If follow is true, streams subsequent new lines up to the maximum duration. |
| QueryWorkloadLogs | [QueryWorkloadLogsRequest](#paas-workloadobs-v1-QueryWorkloadLogsRequest) | [QueryWorkloadLogsResponse](#paas-workloadobs-v1-QueryWorkloadLogsResponse) | The version of GetWorkloadLogs without follow. Returns the most recent limit lines in ascending time order in one response (MCP is unary only, so this exists separately from the streaming one for tools). |
| GetWorkloadMetrics | [GetWorkloadMetricsRequest](#paas-workloadobs-v1-GetWorkloadMetricsRequest) | [GetWorkloadMetricsResponse](#paas-workloadobs-v1-GetWorkloadMetricsResponse) |  |

 



<a name="paas_workspace_v1_workspace-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/workspace/v1/workspace.proto



<a name="paas-workspace-v1-CreateWorkspaceRequest"></a>

### CreateWorkspaceRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| display_name | [string](#string) |  |  |
| image | [string](#string) |  |  |
| plan | [WorkspacePlan](#paas-workspace-v1-WorkspacePlan) |  |  |
| network | [WorkspaceNetwork](#paas-workspace-v1-WorkspaceNetwork) |  |  |
| ttl_seconds | [int32](#int32) |  |  |
| volumes | [WorkspaceVolume](#paas-workspace-v1-WorkspaceVolume) | repeated |  |
| application_access | [WorkspaceApplicationAccess](#paas-workspace-v1-WorkspaceApplicationAccess) | repeated |  |
| task_id | [string](#string) |  |  |






<a name="paas-workspace-v1-DeleteWorkspaceRequest"></a>

### DeleteWorkspaceRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| workspace_id | [string](#string) |  |  |






<a name="paas-workspace-v1-DeleteWorkspaceResponse"></a>

### DeleteWorkspaceResponse







<a name="paas-workspace-v1-ExecCommandRequest"></a>

### ExecCommandRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| workspace_id | [string](#string) |  |  |
| command | [string](#string) | repeated |  |
| timeout_seconds | [int32](#int32) |  |  |






<a name="paas-workspace-v1-ExecCommandResponse"></a>

### ExecCommandResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| exit_code | [int32](#int32) | optional | exit_code is absent when the command did not report one (timed_out). |
| stdout | [string](#string) |  | Bytes that are not UTF-8 are replaced. |
| stderr | [string](#string) |  |  |
| stdout_truncated | [bool](#bool) |  |  |
| stderr_truncated | [bool](#bool) |  |  |
| timed_out | [bool](#bool) |  |  |






<a name="paas-workspace-v1-GetExecRequest"></a>

### GetExecRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| workspace_id | [string](#string) |  |  |
| exec_id | [string](#string) |  |  |
| stdout_offset | [int64](#int64) |  |  |
| stderr_offset | [int64](#int64) |  |  |
| wait_seconds | [int32](#int32) |  |  |






<a name="paas-workspace-v1-GetExecResponse"></a>

### GetExecResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | status is IN_PROGRESS (reason Running) while the command runs, AVAILABLE (reason Exited) once it ended by itself, whatever its exit code, and FAILED (reason TimedOut) when it was killed at its time limit. |
| exit_code | [int32](#int32) | optional | exit_code is set when the command ended by itself. |
| stdout | [string](#string) |  | stdout and stderr are what was read from the offsets, at most 256 KiB each. Bytes that are not UTF-8 are replaced. |
| stderr | [string](#string) |  |  |
| stdout_next_offset | [int64](#int64) |  | The offsets to pass next to continue reading. |
| stderr_next_offset | [int64](#int64) |  |  |
| more_output | [bool](#bool) |  | True while the output written so far is not all returned yet. |






<a name="paas-workspace-v1-GetWorkspaceRequest"></a>

### GetWorkspaceRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| workspace_id | [string](#string) |  |  |






<a name="paas-workspace-v1-ListWorkspaceImagesRequest"></a>

### ListWorkspaceImagesRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-workspace-v1-ListWorkspaceImagesResponse"></a>

### ListWorkspaceImagesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| images | [string](#string) | repeated | images are the platform&#39;s images, usable as written. |
| project_image_prefix | [string](#string) |  | project_image_prefix is what an image of the Project&#39;s own registry starts with; empty when the platform has no registry. |






<a name="paas-workspace-v1-ListWorkspacesRequest"></a>

### ListWorkspacesRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |
| name | [string](#string) |  |  |






<a name="paas-workspace-v1-ListWorkspacesResponse"></a>

### ListWorkspacesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| workspaces | [Workspace](#paas-workspace-v1-Workspace) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-workspace-v1-ReadFileRequest"></a>

### ReadFileRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| workspace_id | [string](#string) |  |  |
| path | [string](#string) |  |  |






<a name="paas-workspace-v1-ReadFileResponse"></a>

### ReadFileResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| text | [string](#string) |  |  |
| data | [bytes](#bytes) |  |  |
| size_bytes | [int32](#int32) |  |  |
| sha256 | [string](#string) |  |  |






<a name="paas-workspace-v1-StartExecRequest"></a>

### StartExecRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| workspace_id | [string](#string) |  |  |
| command | [string](#string) | repeated |  |
| timeout_seconds | [int32](#int32) |  |  |






<a name="paas-workspace-v1-StartExecResponse"></a>

### StartExecResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| exec_id | [string](#string) |  | exec_id identifies the command in GetExec. It is valid until the workspace is deleted. |






<a name="paas-workspace-v1-Workspace"></a>

### Workspace



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| workspace_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| name | [string](#string) |  | name is unique in the Environment and cannot change. |
| display_name | [string](#string) |  |  |
| image | [string](#string) |  |  |
| plan | [WorkspacePlan](#paas-workspace-v1-WorkspacePlan) |  |  |
| network | [WorkspaceNetwork](#paas-workspace-v1-WorkspaceNetwork) |  |  |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | IN_PROGRESS (reason Provisioning, NetworkPolicyMissing, QuotaExceeded, ImagePullFailed), AVAILABLE, FAILED (ToolMissing, PodLost, ...) or DELETING. |
| expire_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| volumes | [WorkspaceVolume](#paas-workspace-v1-WorkspaceVolume) | repeated | The Volumes this workspace shows, as set at creation. |
| application_access | [WorkspaceApplicationAccess](#paas-workspace-v1-WorkspaceApplicationAccess) | repeated | The Applications of the Environment whose ports this workspace may reach, as set at creation (ADR-0174). |






<a name="paas-workspace-v1-WorkspaceApplicationAccess"></a>

### WorkspaceApplicationAccess
WorkspaceApplicationAccess lets a workspace open TCP connections to ports of one Application of
its Environment, and to nothing else in it (ADR-0174). The Application is a relay or a
middleware (Postgres, Redis, ...): a worker Application declares the port with container.port.
The workspace reaches it by the Application&#39;s name, for example postgres:5432 (the Application id works too).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| application | [string](#string) |  |  |
| ports | [int32](#int32) | repeated |  |






<a name="paas-workspace-v1-WorkspaceVolume"></a>

### WorkspaceVolume
WorkspaceVolume shows a directory of a ReadWriteMany Volume of the Environment in a workspace
(ADR-0176). The server picks the directory, so a workspace never sees another one&#39;s files:
tasks/&lt;task_id&gt; when the workspace has a task_id, workspaces/&lt;workspace_id&gt; otherwise. The Volume
is not mounted whole and the path cannot be chosen.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| volume_id | [string](#string) |  | Id of a Volume of the same Environment with access_mode READ_WRITE_MANY. |
| mount_path | [string](#string) |  | Absolute path in the workspace where the writable directory appears, for example /repo. |
| shared_mount_path | [string](#string) |  | Optional absolute path where the Volume&#39;s shared/ directory appears, read-only. |






<a name="paas-workspace-v1-WriteFileRequest"></a>

### WriteFileRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| workspace_id | [string](#string) |  |  |
| path | [string](#string) |  |  |
| text | [string](#string) |  |  |
| data | [bytes](#bytes) |  |  |






<a name="paas-workspace-v1-WriteFileResponse"></a>

### WriteFileResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| path | [string](#string) |  |  |
| size_bytes | [int32](#int32) |  |  |
| sha256 | [string](#string) |  |  |





 


<a name="paas-workspace-v1-WorkspaceNetwork"></a>

### WorkspaceNetwork


| Name | Number | Description |
| ---- | ------ | ----------- |
| WORKSPACE_NETWORK_UNSPECIFIED | 0 |  |
| WORKSPACE_NETWORK_NONE | 1 | All traffic is denied, DNS included. |
| WORKSPACE_NETWORK_INTERNET | 2 | Egress to public addresses and DNS. Ingress stays denied. |



<a name="paas-workspace-v1-WorkspacePlan"></a>

### WorkspacePlan


| Name | Number | Description |
| ---- | ------ | ----------- |
| WORKSPACE_PLAN_UNSPECIFIED | 0 |  |
| WORKSPACE_PLAN_SMALL | 1 | 0.5 CPU, 512 MiB of memory, 2 GiB of disk. |
| WORKSPACE_PLAN_MEDIUM | 2 | 1 CPU, 1 GiB of memory, 4 GiB of disk. |
| WORKSPACE_PLAN_LARGE | 3 | 4 CPU, 8 GiB of memory, 20 GiB of disk. Counts against the Environment quota, whose default (4 CPU requested) is too small for it: raise the quota first. |


 

 


<a name="paas-workspace-v1-WorkspaceService"></a>

### WorkspaceService
docs/design/workspace-design.md, ADR-0161. A Workspace is a closed gVisor Pod in an
Environment, driven over Kubernetes exec. The Workspace CRD is the source of truth; there is no
database. Every RPC takes project_id (and, except ListWorkspaceImages, environment_id) and is
authorised on project_id.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateWorkspace | [CreateWorkspaceRequest](#paas-workspace-v1-CreateWorkspaceRequest) | [Workspace](#paas-workspace-v1-Workspace) |  |
| GetWorkspace | [GetWorkspaceRequest](#paas-workspace-v1-GetWorkspaceRequest) | [Workspace](#paas-workspace-v1-Workspace) |  |
| ListWorkspaces | [ListWorkspacesRequest](#paas-workspace-v1-ListWorkspacesRequest) | [ListWorkspacesResponse](#paas-workspace-v1-ListWorkspacesResponse) |  |
| ListWorkspaceImages | [ListWorkspaceImagesRequest](#paas-workspace-v1-ListWorkspaceImagesRequest) | [ListWorkspaceImagesResponse](#paas-workspace-v1-ListWorkspaceImagesResponse) |  |
| DeleteWorkspace | [DeleteWorkspaceRequest](#paas-workspace-v1-DeleteWorkspaceRequest) | [DeleteWorkspaceResponse](#paas-workspace-v1-DeleteWorkspaceResponse) |  |
| ExecCommand | [ExecCommandRequest](#paas-workspace-v1-ExecCommandRequest) | [ExecCommandResponse](#paas-workspace-v1-ExecCommandResponse) | ExecCommand runs one command and returns when it ends or its time limit passes. |
| StartExec | [StartExecRequest](#paas-workspace-v1-StartExecRequest) | [StartExecResponse](#paas-workspace-v1-StartExecResponse) | StartExec starts one command that may outlive the request. GetExec reads its state and output. |
| GetExec | [GetExecRequest](#paas-workspace-v1-GetExecRequest) | [GetExecResponse](#paas-workspace-v1-GetExecResponse) | GetExec returns the state of a command started by StartExec and its output from an offset. |
| WriteFile | [WriteFileRequest](#paas-workspace-v1-WriteFileRequest) | [WriteFileResponse](#paas-workspace-v1-WriteFileResponse) |  |
| ReadFile | [ReadFileRequest](#paas-workspace-v1-ReadFileRequest) | [ReadFileResponse](#paas-workspace-v1-ReadFileResponse) |  |

 



## Scalar Value Types

| .proto Type | Notes | C++ | Java | Python | Go | C# | PHP | Ruby |
| ----------- | ----- | --- | ---- | ------ | -- | -- | --- | ---- |
| <a name="double" /> double |  | double | double | float | float64 | double | float | Float |
| <a name="float" /> float |  | float | float | float | float32 | float | float | Float |
| <a name="int32" /> int32 | Uses variable-length encoding. Inefficient for encoding negative numbers – if your field is likely to have negative values, use sint32 instead. | int32 | int | int | int32 | int | integer | Bignum or Fixnum (as required) |
| <a name="int64" /> int64 | Uses variable-length encoding. Inefficient for encoding negative numbers – if your field is likely to have negative values, use sint64 instead. | int64 | long | int/long | int64 | long | integer/string | Bignum |
| <a name="uint32" /> uint32 | Uses variable-length encoding. | uint32 | int | int/long | uint32 | uint | integer | Bignum or Fixnum (as required) |
| <a name="uint64" /> uint64 | Uses variable-length encoding. | uint64 | long | int/long | uint64 | ulong | integer/string | Bignum or Fixnum (as required) |
| <a name="sint32" /> sint32 | Uses variable-length encoding. Signed int value. These more efficiently encode negative numbers than regular int32s. | int32 | int | int | int32 | int | integer | Bignum or Fixnum (as required) |
| <a name="sint64" /> sint64 | Uses variable-length encoding. Signed int value. These more efficiently encode negative numbers than regular int64s. | int64 | long | int/long | int64 | long | integer/string | Bignum |
| <a name="fixed32" /> fixed32 | Always four bytes. More efficient than uint32 if values are often greater than 2^28. | uint32 | int | int | uint32 | uint | integer | Bignum or Fixnum (as required) |
| <a name="fixed64" /> fixed64 | Always eight bytes. More efficient than uint64 if values are often greater than 2^56. | uint64 | long | int/long | uint64 | ulong | integer/string | Bignum |
| <a name="sfixed32" /> sfixed32 | Always four bytes. | int32 | int | int | int32 | int | integer | Bignum or Fixnum (as required) |
| <a name="sfixed64" /> sfixed64 | Always eight bytes. | int64 | long | int/long | int64 | long | integer/string | Bignum |
| <a name="bool" /> bool |  | bool | boolean | boolean | bool | bool | boolean | TrueClass/FalseClass |
| <a name="string" /> string | A string must always contain UTF-8 encoded or 7-bit ASCII text. | string | String | str/unicode | string | string | string | String (UTF-8) |
| <a name="bytes" /> bytes | May contain any arbitrary sequence of bytes. | string | ByteString | str | []byte | ByteString | string | String (ASCII-8BIT) |

