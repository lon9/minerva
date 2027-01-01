# Protocol Documentation
<a name="top"></a>

## Table of Contents

- [paas/ai/v1/ai_operator.proto](#paas_ai_v1_ai_operator-proto)
    - [CreateOperatorAiCredentialRequest](#paas-ai-v1-CreateOperatorAiCredentialRequest)
    - [DeleteOperatorAiCredentialResponse](#paas-ai-v1-DeleteOperatorAiCredentialResponse)
    - [GetOperatorAiCredentialRequest](#paas-ai-v1-GetOperatorAiCredentialRequest)
  
    - [AiOperatorService](#paas-ai-v1-AiOperatorService)
  
- [paas/application/v1/application_platform.proto](#paas_application_v1_application_platform-proto)
    - [FindWorkloadsUsingImageRequest](#paas-application-v1-FindWorkloadsUsingImageRequest)
    - [FindWorkloadsUsingImageResponse](#paas-application-v1-FindWorkloadsUsingImageResponse)
    - [GetEnvironmentStatusRequest](#paas-application-v1-GetEnvironmentStatusRequest)
    - [GetEnvironmentStatusResponse](#paas-application-v1-GetEnvironmentStatusResponse)
    - [ImageUser](#paas-application-v1-ImageUser)
    - [MintGitHubInstallationTokenRequest](#paas-application-v1-MintGitHubInstallationTokenRequest)
    - [MintGitHubInstallationTokenResponse](#paas-application-v1-MintGitHubInstallationTokenResponse)
    - [SetEnvironmentSuspendedRequest](#paas-application-v1-SetEnvironmentSuspendedRequest)
    - [SetEnvironmentSuspendedResponse](#paas-application-v1-SetEnvironmentSuspendedResponse)
    - [VerifyApplicationOwnershipRequest](#paas-application-v1-VerifyApplicationOwnershipRequest)
    - [VerifyApplicationOwnershipResponse](#paas-application-v1-VerifyApplicationOwnershipResponse)
    - [VerifyJobOwnershipRequest](#paas-application-v1-VerifyJobOwnershipRequest)
    - [VerifyJobOwnershipResponse](#paas-application-v1-VerifyJobOwnershipResponse)
  
    - [ApplicationPlatformService](#paas-application-v1-ApplicationPlatformService)
  
- [paas/application/v1/application_platform_admin.proto](#paas_application_v1_application_platform_admin-proto)
    - [ListOrphanedResourcesRequest](#paas-application-v1-ListOrphanedResourcesRequest)
    - [ListOrphanedResourcesResponse](#paas-application-v1-ListOrphanedResourcesResponse)
    - [OrphanKindCount](#paas-application-v1-OrphanKindCount)
    - [OrphanedResource](#paas-application-v1-OrphanedResource)
  
    - [ApplicationPlatformAdminService](#paas-application-v1-ApplicationPlatformAdminService)
  
- [paas/audit/v1/audit_platform.proto](#paas_audit_v1_audit_platform-proto)
    - [ArchiveBucket](#paas-audit-v1-ArchiveBucket)
    - [GetPlatformAuditEventRequest](#paas-audit-v1-GetPlatformAuditEventRequest)
    - [ListArchiveBucketsRequest](#paas-audit-v1-ListArchiveBucketsRequest)
    - [ListArchiveBucketsResponse](#paas-audit-v1-ListArchiveBucketsResponse)
    - [ListPlatformAuditEventsRequest](#paas-audit-v1-ListPlatformAuditEventsRequest)
    - [ListPlatformAuditEventsResponse](#paas-audit-v1-ListPlatformAuditEventsResponse)
  
    - [AuditPlatformAdminService](#paas-audit-v1-AuditPlatformAdminService)
  
- [paas/database/v1/database_platform_admin.proto](#paas_database_v1_database_platform_admin-proto)
    - [DatabaseSummary](#paas-database-v1-DatabaseSummary)
    - [ForceStopDatabaseRequest](#paas-database-v1-ForceStopDatabaseRequest)
    - [ForceStopDatabaseResponse](#paas-database-v1-ForceStopDatabaseResponse)
    - [ListDatabasesAcrossProjectsRequest](#paas-database-v1-ListDatabasesAcrossProjectsRequest)
    - [ListDatabasesAcrossProjectsResponse](#paas-database-v1-ListDatabasesAcrossProjectsResponse)
  
    - [DatabasePlatformAdminService](#paas-database-v1-DatabasePlatformAdminService)
  
- [paas/function/v1/function_platform.proto](#paas_function_v1_function_platform-proto)
    - [VerifyFunctionOwnershipRequest](#paas-function-v1-VerifyFunctionOwnershipRequest)
    - [VerifyFunctionOwnershipResponse](#paas-function-v1-VerifyFunctionOwnershipResponse)
  
    - [FunctionPlatformService](#paas-function-v1-FunctionPlatformService)
  
- [paas/function/v1/function_platform_admin.proto](#paas_function_v1_function_platform_admin-proto)
    - [FunctionSummary](#paas-function-v1-FunctionSummary)
    - [ListFunctionsAcrossProjectsRequest](#paas-function-v1-ListFunctionsAcrossProjectsRequest)
    - [ListFunctionsAcrossProjectsResponse](#paas-function-v1-ListFunctionsAcrossProjectsResponse)
  
    - [FunctionPlatformAdminService](#paas-function-v1-FunctionPlatformAdminService)
  
- [paas/serviceoperator/v1/service_operator.proto](#paas_serviceoperator_v1_service_operator-proto)
    - [DescribeCatalogRequest](#paas-serviceoperator-v1-DescribeCatalogRequest)
    - [DescribeCatalogResponse](#paas-serviceoperator-v1-DescribeCatalogResponse)
    - [OnEnvironmentDeletedRequest](#paas-serviceoperator-v1-OnEnvironmentDeletedRequest)
    - [OnEnvironmentDeletedResponse](#paas-serviceoperator-v1-OnEnvironmentDeletedResponse)
    - [OnProjectDeletedRequest](#paas-serviceoperator-v1-OnProjectDeletedRequest)
    - [OnProjectDeletedResponse](#paas-serviceoperator-v1-OnProjectDeletedResponse)
    - [OnProjectServiceEnabledRequest](#paas-serviceoperator-v1-OnProjectServiceEnabledRequest)
    - [OnProjectServiceEnabledResponse](#paas-serviceoperator-v1-OnProjectServiceEnabledResponse)
    - [OnTaskClosedRequest](#paas-serviceoperator-v1-OnTaskClosedRequest)
    - [OnTaskClosedResponse](#paas-serviceoperator-v1-OnTaskClosedResponse)
    - [PermissionSpec](#paas-serviceoperator-v1-PermissionSpec)
    - [PredefinedRoleSpec](#paas-serviceoperator-v1-PredefinedRoleSpec)
    - [ServiceDependency](#paas-serviceoperator-v1-ServiceDependency)
    - [ServiceLifecycleSpec](#paas-serviceoperator-v1-ServiceLifecycleSpec)
  
    - [Enablement](#paas-serviceoperator-v1-Enablement)
    - [OnProjectDeletedResponse.Status](#paas-serviceoperator-v1-OnProjectDeletedResponse-Status)
    - [OnTaskClosedResponse.Status](#paas-serviceoperator-v1-OnTaskClosedResponse-Status)
    - [PermissionTier](#paas-serviceoperator-v1-PermissionTier)
    - [ServiceDependency.Kind](#paas-serviceoperator-v1-ServiceDependency-Kind)
  
    - [ServiceOperatorService](#paas-serviceoperator-v1-ServiceOperatorService)
  
- [paas/iam/v1/iam_platform_admin.proto](#paas_iam_v1_iam_platform_admin-proto)
    - [CheckClusterTokenTrustRequest](#paas-iam-v1-CheckClusterTokenTrustRequest)
    - [CheckClusterTokenTrustResponse](#paas-iam-v1-CheckClusterTokenTrustResponse)
    - [CheckRevokedMcpClientsRequest](#paas-iam-v1-CheckRevokedMcpClientsRequest)
    - [CheckRevokedMcpClientsResponse](#paas-iam-v1-CheckRevokedMcpClientsResponse)
    - [CheckUserRequest](#paas-iam-v1-CheckUserRequest)
    - [CheckUserResponse](#paas-iam-v1-CheckUserResponse)
    - [CreateAccessRequestRequest](#paas-iam-v1-CreateAccessRequestRequest)
    - [CreateIdentityProviderRequest](#paas-iam-v1-CreateIdentityProviderRequest)
    - [CreateInternalServiceAccountRequest](#paas-iam-v1-CreateInternalServiceAccountRequest)
    - [CreateInternalServiceAccountResponse](#paas-iam-v1-CreateInternalServiceAccountResponse)
    - [DeactivateUserRequest](#paas-iam-v1-DeactivateUserRequest)
    - [DeactivateUserResponse](#paas-iam-v1-DeactivateUserResponse)
    - [DeleteIdentityProviderRequest](#paas-iam-v1-DeleteIdentityProviderRequest)
    - [DeleteIdentityProviderResponse](#paas-iam-v1-DeleteIdentityProviderResponse)
    - [GetAppliedProjectServicesRequest](#paas-iam-v1-GetAppliedProjectServicesRequest)
    - [GetAppliedProjectServicesResponse](#paas-iam-v1-GetAppliedProjectServicesResponse)
    - [GetTrustedSystemServiceByNameRequest](#paas-iam-v1-GetTrustedSystemServiceByNameRequest)
    - [GrantOperatorRequest](#paas-iam-v1-GrantOperatorRequest)
    - [GrantOperatorResponse](#paas-iam-v1-GrantOperatorResponse)
    - [GrantProjectAdminRoleRequest](#paas-iam-v1-GrantProjectAdminRoleRequest)
    - [GrantRoleToProjectAgentRequest](#paas-iam-v1-GrantRoleToProjectAgentRequest)
    - [GrantRoleToServiceGroupRequest](#paas-iam-v1-GrantRoleToServiceGroupRequest)
    - [IdentityProvider](#paas-iam-v1-IdentityProvider)
    - [InitializeServiceCatalogRequest](#paas-iam-v1-InitializeServiceCatalogRequest)
    - [InitializeServiceCatalogResponse](#paas-iam-v1-InitializeServiceCatalogResponse)
    - [JoinServiceGroupRequest](#paas-iam-v1-JoinServiceGroupRequest)
    - [JoinServiceGroupResponse](#paas-iam-v1-JoinServiceGroupResponse)
    - [LeaveServiceGroupRequest](#paas-iam-v1-LeaveServiceGroupRequest)
    - [LeaveServiceGroupResponse](#paas-iam-v1-LeaveServiceGroupResponse)
    - [ListAllUsersRequest](#paas-iam-v1-ListAllUsersRequest)
    - [ListIdentityProvidersRequest](#paas-iam-v1-ListIdentityProvidersRequest)
    - [ListIdentityProvidersResponse](#paas-iam-v1-ListIdentityProvidersResponse)
    - [ListInternalServiceAccountsRequest](#paas-iam-v1-ListInternalServiceAccountsRequest)
    - [ListInternalServiceAccountsResponse](#paas-iam-v1-ListInternalServiceAccountsResponse)
    - [ListOperatorsRequest](#paas-iam-v1-ListOperatorsRequest)
    - [ListOperatorsResponse](#paas-iam-v1-ListOperatorsResponse)
    - [ListPlatformAccessRequestsRequest](#paas-iam-v1-ListPlatformAccessRequestsRequest)
    - [ListProjectServiceAccountsRequest](#paas-iam-v1-ListProjectServiceAccountsRequest)
    - [ListProjectServiceAccountsResponse](#paas-iam-v1-ListProjectServiceAccountsResponse)
    - [ListRegisteredServicesRequest](#paas-iam-v1-ListRegisteredServicesRequest)
    - [ListRegisteredServicesResponse](#paas-iam-v1-ListRegisteredServicesResponse)
    - [ListTrustedSystemServicesRequest](#paas-iam-v1-ListTrustedSystemServicesRequest)
    - [ListTrustedSystemServicesResponse](#paas-iam-v1-ListTrustedSystemServicesResponse)
    - [ReactivateUserRequest](#paas-iam-v1-ReactivateUserRequest)
    - [ReactivateUserResponse](#paas-iam-v1-ReactivateUserResponse)
    - [RegisterPermissionRequest](#paas-iam-v1-RegisterPermissionRequest)
    - [RegisterPermissionResponse](#paas-iam-v1-RegisterPermissionResponse)
    - [RegisterPredefinedRoleRequest](#paas-iam-v1-RegisterPredefinedRoleRequest)
    - [RegisterTrustedSystemServiceRequest](#paas-iam-v1-RegisterTrustedSystemServiceRequest)
    - [RegisterTrustedSystemServiceResponse](#paas-iam-v1-RegisterTrustedSystemServiceResponse)
    - [RegisteredService](#paas-iam-v1-RegisteredService)
    - [RemovePrincipalFromOrganizationRequest](#paas-iam-v1-RemovePrincipalFromOrganizationRequest)
    - [RemovePrincipalFromOrganizationResponse](#paas-iam-v1-RemovePrincipalFromOrganizationResponse)
    - [ResolveProjectAgentRequest](#paas-iam-v1-ResolveProjectAgentRequest)
    - [ResolveProjectAgentResponse](#paas-iam-v1-ResolveProjectAgentResponse)
    - [RevokeOperatorRequest](#paas-iam-v1-RevokeOperatorRequest)
    - [RevokeOperatorResponse](#paas-iam-v1-RevokeOperatorResponse)
    - [RevokeTrustedSystemServiceRequest](#paas-iam-v1-RevokeTrustedSystemServiceRequest)
    - [RevokeTrustedSystemServiceResponse](#paas-iam-v1-RevokeTrustedSystemServiceResponse)
    - [RotateServiceAccountSecretRequest](#paas-iam-v1-RotateServiceAccountSecretRequest)
    - [RotateServiceAccountSecretResponse](#paas-iam-v1-RotateServiceAccountSecretResponse)
    - [SeedIAMPermissionsRequest](#paas-iam-v1-SeedIAMPermissionsRequest)
    - [SeedIAMPermissionsResponse](#paas-iam-v1-SeedIAMPermissionsResponse)
    - [SetIdentityProviderEnabledRequest](#paas-iam-v1-SetIdentityProviderEnabledRequest)
    - [SetOperatorNotificationRecipientRequest](#paas-iam-v1-SetOperatorNotificationRecipientRequest)
    - [SetOperatorNotificationRecipientResponse](#paas-iam-v1-SetOperatorNotificationRecipientResponse)
    - [TrustedSystemService](#paas-iam-v1-TrustedSystemService)
    - [UpdateIdentityProviderRequest](#paas-iam-v1-UpdateIdentityProviderRequest)
    - [UserMcpClient](#paas-iam-v1-UserMcpClient)
    - [WhoAmIRequest](#paas-iam-v1-WhoAmIRequest)
    - [WhoAmIResponse](#paas-iam-v1-WhoAmIResponse)
    - [WithdrawAccessRequestRequest](#paas-iam-v1-WithdrawAccessRequestRequest)
  
    - [PermissionTier](#paas-iam-v1-PermissionTier)
  
    - [IamPlatformAdminService](#paas-iam-v1-IamPlatformAdminService)
  
- [paas/manifest/v1/manifest_platform.proto](#paas_manifest_v1_manifest_platform-proto)
    - [AddCommonTemplateVersionRequest](#paas-manifest-v1-AddCommonTemplateVersionRequest)
    - [CreateCommonTemplateRequest](#paas-manifest-v1-CreateCommonTemplateRequest)
    - [DeleteCommonTemplateRequest](#paas-manifest-v1-DeleteCommonTemplateRequest)
    - [DeleteCommonTemplateResponse](#paas-manifest-v1-DeleteCommonTemplateResponse)
    - [GetCommonTemplateRequest](#paas-manifest-v1-GetCommonTemplateRequest)
    - [ListCommonTemplatesRequest](#paas-manifest-v1-ListCommonTemplatesRequest)
    - [ListCommonTemplatesResponse](#paas-manifest-v1-ListCommonTemplatesResponse)
  
    - [ManifestPlatformAdminService](#paas-manifest-v1-ManifestPlatformAdminService)
  
- [paas/metering/v1/metering_platform_admin.proto](#paas_metering_v1_metering_platform_admin-proto)
    - [CollectorSourceStatus](#paas-metering-v1-CollectorSourceStatus)
    - [ExportUsageRequest](#paas-metering-v1-ExportUsageRequest)
    - [ExportUsageResponse](#paas-metering-v1-ExportUsageResponse)
    - [GetCollectorStatusRequest](#paas-metering-v1-GetCollectorStatusRequest)
    - [GetCollectorStatusResponse](#paas-metering-v1-GetCollectorStatusResponse)
    - [GetOrganizationUsageRequest](#paas-metering-v1-GetOrganizationUsageRequest)
    - [GetOrganizationUsageResponse](#paas-metering-v1-GetOrganizationUsageResponse)
    - [ListUsageAcrossProjectsRequest](#paas-metering-v1-ListUsageAcrossProjectsRequest)
    - [ListUsageAcrossProjectsResponse](#paas-metering-v1-ListUsageAcrossProjectsResponse)
    - [MeterTotal](#paas-metering-v1-MeterTotal)
    - [ProjectMeterUsage](#paas-metering-v1-ProjectMeterUsage)
    - [ProjectUsage](#paas-metering-v1-ProjectUsage)
    - [UsageRecord](#paas-metering-v1-UsageRecord)
  
    - [MeteringPlatformAdminService](#paas-metering-v1-MeteringPlatformAdminService)
  
- [paas/notification/v1/notification_platform.proto](#paas_notification_v1_notification_platform-proto)
    - [SendNotificationRequest](#paas-notification-v1-SendNotificationRequest)
    - [SendNotificationResponse](#paas-notification-v1-SendNotificationResponse)
  
    - [NotificationPlatformAdminService](#paas-notification-v1-NotificationPlatformAdminService)
  
- [paas/organization/v1/organization_platform.proto](#paas_organization_v1_organization_platform-proto)
    - [CheckMembershipRequest](#paas-organization-v1-CheckMembershipRequest)
    - [CheckMembershipResponse](#paas-organization-v1-CheckMembershipResponse)
    - [EnsurePlatformOrganizationMembershipRequest](#paas-organization-v1-EnsurePlatformOrganizationMembershipRequest)
    - [EnsurePlatformOrganizationMembershipResponse](#paas-organization-v1-EnsurePlatformOrganizationMembershipResponse)
    - [ListMemberPrincipalIDsRequest](#paas-organization-v1-ListMemberPrincipalIDsRequest)
    - [ListMemberPrincipalIDsResponse](#paas-organization-v1-ListMemberPrincipalIDsResponse)
    - [ListOrganizationIDsForPrincipalRequest](#paas-organization-v1-ListOrganizationIDsForPrincipalRequest)
    - [ListOrganizationIDsForPrincipalResponse](#paas-organization-v1-ListOrganizationIDsForPrincipalResponse)
  
    - [OrganizationPlatformAdminService](#paas-organization-v1-OrganizationPlatformAdminService)
  
- [paas/project/v1/project_platform.proto](#paas_project_v1_project_platform-proto)
    - [CheckTaskOpenRequest](#paas-project-v1-CheckTaskOpenRequest)
    - [CheckTaskOpenResponse](#paas-project-v1-CheckTaskOpenResponse)
    - [ClusterInfo](#paas-project-v1-ClusterInfo)
    - [EnableCoreServicesForInternalProjectRequest](#paas-project-v1-EnableCoreServicesForInternalProjectRequest)
    - [EnableCoreServicesForInternalProjectResponse](#paas-project-v1-EnableCoreServicesForInternalProjectResponse)
    - [FindMissingResourcesRequest](#paas-project-v1-FindMissingResourcesRequest)
    - [FindMissingResourcesResponse](#paas-project-v1-FindMissingResourcesResponse)
    - [FiringAlert](#paas-project-v1-FiringAlert)
    - [GetEnvironmentPlacementRequest](#paas-project-v1-GetEnvironmentPlacementRequest)
    - [GetEnvironmentPlacementResponse](#paas-project-v1-GetEnvironmentPlacementResponse)
    - [GetProjectDeletionRequest](#paas-project-v1-GetProjectDeletionRequest)
    - [GetProjectDeletionResponse](#paas-project-v1-GetProjectDeletionResponse)
    - [GetProjectOrganizationsRequest](#paas-project-v1-GetProjectOrganizationsRequest)
    - [GetProjectOrganizationsResponse](#paas-project-v1-GetProjectOrganizationsResponse)
    - [GetProjectOrganizationsResponse.OrganizationIdsEntry](#paas-project-v1-GetProjectOrganizationsResponse-OrganizationIdsEntry)
    - [GetProjectStateRequest](#paas-project-v1-GetProjectStateRequest)
    - [GetProjectStateResponse](#paas-project-v1-GetProjectStateResponse)
    - [ListClustersRequest](#paas-project-v1-ListClustersRequest)
    - [ListClustersResponse](#paas-project-v1-ListClustersResponse)
    - [ListFiringAlertsRequest](#paas-project-v1-ListFiringAlertsRequest)
    - [ListFiringAlertsResponse](#paas-project-v1-ListFiringAlertsResponse)
    - [ListProjectDeletionsRequest](#paas-project-v1-ListProjectDeletionsRequest)
    - [ListProjectDeletionsResponse](#paas-project-v1-ListProjectDeletionsResponse)
    - [ListProjectIdsByOrganizationRequest](#paas-project-v1-ListProjectIdsByOrganizationRequest)
    - [ListProjectIdsByOrganizationResponse](#paas-project-v1-ListProjectIdsByOrganizationResponse)
    - [ProjectDeletionEdge](#paas-project-v1-ProjectDeletionEdge)
    - [ProjectDeletionSummary](#paas-project-v1-ProjectDeletionSummary)
    - [ProjectDeletionTask](#paas-project-v1-ProjectDeletionTask)
    - [ProjectDeletionTaskCounts](#paas-project-v1-ProjectDeletionTaskCounts)
    - [ProjectQuotaCount](#paas-project-v1-ProjectQuotaCount)
    - [ReconcileQuotaRequest](#paas-project-v1-ReconcileQuotaRequest)
    - [ReconcileQuotaResponse](#paas-project-v1-ReconcileQuotaResponse)
    - [RecordClusterVerificationRequest](#paas-project-v1-RecordClusterVerificationRequest)
    - [RecordClusterVerificationResponse](#paas-project-v1-RecordClusterVerificationResponse)
    - [RemoveClusterRequest](#paas-project-v1-RemoveClusterRequest)
    - [RemoveClusterResponse](#paas-project-v1-RemoveClusterResponse)
    - [ReserveQuotaRequest](#paas-project-v1-ReserveQuotaRequest)
    - [ReserveQuotaResponse](#paas-project-v1-ReserveQuotaResponse)
    - [RetryProjectDeletionTaskRequest](#paas-project-v1-RetryProjectDeletionTaskRequest)
    - [RetryProjectDeletionTaskResponse](#paas-project-v1-RetryProjectDeletionTaskResponse)
    - [SetClusterStateRequest](#paas-project-v1-SetClusterStateRequest)
    - [SetClusterStateResponse](#paas-project-v1-SetClusterStateResponse)
    - [SkipProjectDeletionTaskRequest](#paas-project-v1-SkipProjectDeletionTaskRequest)
    - [SkipProjectDeletionTaskResponse](#paas-project-v1-SkipProjectDeletionTaskResponse)
    - [UpdateClusterLimitsRequest](#paas-project-v1-UpdateClusterLimitsRequest)
    - [UpdateClusterLimitsResponse](#paas-project-v1-UpdateClusterLimitsResponse)
  
    - [ProjectDeletionEdgeKind](#paas-project-v1-ProjectDeletionEdgeKind)
    - [ProjectDeletionTaskState](#paas-project-v1-ProjectDeletionTaskState)
  
    - [ProjectPlatformAdminService](#paas-project-v1-ProjectPlatformAdminService)
  
- [paas/pubsub/v1/pubsub_platform.proto](#paas_pubsub_v1_pubsub_platform-proto)
    - [ListAllAccountsRequest](#paas-pubsub-v1-ListAllAccountsRequest)
    - [ListAllAccountsResponse](#paas-pubsub-v1-ListAllAccountsResponse)
    - [PubSubAccount](#paas-pubsub-v1-PubSubAccount)
    - [ResumeAccountRequest](#paas-pubsub-v1-ResumeAccountRequest)
    - [SuspendAccountRequest](#paas-pubsub-v1-SuspendAccountRequest)
  
    - [PubSubPlatformAdminService](#paas-pubsub-v1-PubSubPlatformAdminService)
  
- [paas/routing/v1/routing_platform.proto](#paas_routing_v1_routing_platform-proto)
    - [BlockHostnameRequest](#paas-routing-v1-BlockHostnameRequest)
    - [BlockedHostname](#paas-routing-v1-BlockedHostname)
    - [ForceReleaseCustomDomainRequest](#paas-routing-v1-ForceReleaseCustomDomainRequest)
    - [ListAllCustomDomainsRequest](#paas-routing-v1-ListAllCustomDomainsRequest)
    - [ListBlockedHostnamesRequest](#paas-routing-v1-ListBlockedHostnamesRequest)
    - [ListBlockedHostnamesResponse](#paas-routing-v1-ListBlockedHostnamesResponse)
    - [UnblockHostnameRequest](#paas-routing-v1-UnblockHostnameRequest)
    - [UnblockHostnameResponse](#paas-routing-v1-UnblockHostnameResponse)
  
    - [RoutingPlatformAdminService](#paas-routing-v1-RoutingPlatformAdminService)
  
- [paas/secret/v1/secret_platform.proto](#paas_secret_v1_secret_platform-proto)
    - [AccessSecretVersionOnBehalfRequest](#paas-secret-v1-AccessSecretVersionOnBehalfRequest)
  
    - [SecretPlatformService](#paas-secret-v1-SecretPlatformService)
  
- [paas/storage/v1/storage_platform.proto](#paas_storage_v1_storage_platform-proto)
    - [EnsureSystemBucketRequest](#paas-storage-v1-EnsureSystemBucketRequest)
    - [EnsureSystemBucketResponse](#paas-storage-v1-EnsureSystemBucketResponse)
    - [ExpireSystemBucketPrefixRequest](#paas-storage-v1-ExpireSystemBucketPrefixRequest)
    - [ExpireSystemBucketPrefixResponse](#paas-storage-v1-ExpireSystemBucketPrefixResponse)
    - [GetBucketReadCredentialsRequest](#paas-storage-v1-GetBucketReadCredentialsRequest)
    - [GetSystemBucketCredentialsRequest](#paas-storage-v1-GetSystemBucketCredentialsRequest)
  
    - [StoragePlatformAdminService](#paas-storage-v1-StoragePlatformAdminService)
  
- [Scalar Value Types](#scalar-value-types)



<a name="paas_ai_v1_ai_operator-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/ai/v1/ai_operator.proto



<a name="paas-ai-v1-CreateOperatorAiCredentialRequest"></a>

### CreateOperatorAiCredentialRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| provider | [AiProvider](#paas-ai-v1-AiProvider) |  |  |
| base_url | [string](#string) |  |  |
| api_key | [string](#string) |  |  |
| fast_model | [string](#string) |  |  |
| smart_model | [string](#string) |  |  |






<a name="paas-ai-v1-DeleteOperatorAiCredentialResponse"></a>

### DeleteOperatorAiCredentialResponse







<a name="paas-ai-v1-GetOperatorAiCredentialRequest"></a>

### GetOperatorAiCredentialRequest
OPERATOR scope has only one row, so there is no field to specify. NOT_FOUND if there is none.





 

 

 


<a name="paas-ai-v1-AiOperatorService"></a>

### AiOperatorService
ai-service-design.md 5.2. Manages operator-scope credentials (dedicated to operator features
such as the Operator Console assistant; never used to resolve tenant credentials).
Protected by the is_operator claim and served only on the operator-only entry point (ADR-0017).
OPERATOR scope has only one row. Messages are shared with ai.proto.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateOperatorAiCredential | [CreateOperatorAiCredentialRequest](#paas-ai-v1-CreateOperatorAiCredentialRequest) | [AiCredential](#paas-ai-v1-AiCredential) |  |
| UpdateOperatorAiCredential | [UpdateAiCredentialRequest](#paas-ai-v1-UpdateAiCredentialRequest) | [AiCredential](#paas-ai-v1-AiCredential) | resource.etag is required: INVALID_ARGUMENT if missing, ABORTED if stale. |
| DeleteOperatorAiCredential | [DeleteAiCredentialRequest](#paas-ai-v1-DeleteAiCredentialRequest) | [DeleteOperatorAiCredentialResponse](#paas-ai-v1-DeleteOperatorAiCredentialResponse) |  |
| SetOperatorAiCredentialEnabled | [SetAiCredentialEnabledRequest](#paas-ai-v1-SetAiCredentialEnabledRequest) | [AiCredential](#paas-ai-v1-AiCredential) |  |
| GetOperatorAiCredential | [GetOperatorAiCredentialRequest](#paas-ai-v1-GetOperatorAiCredentialRequest) | [AiCredential](#paas-ai-v1-AiCredential) |  |
| VerifyOperatorAiCredential | [VerifyAiCredentialRequest](#paas-ai-v1-VerifyAiCredentialRequest) | [AiCredential](#paas-ai-v1-AiCredential) |  |

 



<a name="paas_application_v1_application_platform-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/application/v1/application_platform.proto



<a name="paas-application-v1-FindWorkloadsUsingImageRequest"></a>

### FindWorkloadsUsingImageRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| repository | [string](#string) |  | Repository name within the Project&#39;s registry namespace (without &#34;&lt;project_id&gt;/&#34;). |
| digest | [string](#string) |  | If empty, any image of the repository matches. If given, an exact match of &#34;sha256:...&#34;. |






<a name="paas-application-v1-FindWorkloadsUsingImageResponse"></a>

### FindWorkloadsUsingImageResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| users | [ImageUser](#paas-application-v1-ImageUser) | repeated | The first 10 at most. |
| total | [int32](#int32) |  | Total number of matches. It can be larger than users. |






<a name="paas-application-v1-GetEnvironmentStatusRequest"></a>

### GetEnvironmentStatusRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| cluster_id | [string](#string) |  | Workload cluster the Environment is on. It is a value the caller (Project Service) holds, which lets Application Service skip its own cluster resolution (that uses permissions which require Application to be enabled for the Project). The caller also guarantees that the Environment exists. |






<a name="paas-application-v1-GetEnvironmentStatusResponse"></a>

### GetEnvironmentStatusResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  |  |






<a name="paas-application-v1-ImageUser"></a>

### ImageUser
ImageUser is one workload that uses the image.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| environment_id | [string](#string) |  |  |
| kind | [string](#string) |  | &#34;Release&#34; (Application), &#34;FunctionVersion&#34; (Function) or &#34;Job&#34; (Job). |
| workload_id | [string](#string) |  | ID of the Application or ID of the Function. |
| version_id | [string](#string) |  | Name of the Release or FunctionVersion. Empty for a Job, which has no versions. |
| phase | [string](#string) |  | Pending / RollingOut / Active for a Release, Pending / Ready for a FunctionVersion. |






<a name="paas-application-v1-MintGitHubInstallationTokenRequest"></a>

### MintGitHubInstallationTokenRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| git_credential_id | [string](#string) |  |  |






<a name="paas-application-v1-MintGitHubInstallationTokenResponse"></a>

### MintGitHubInstallationTokenResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| token | [string](#string) |  | Token for one repository with contents:read only. Valid for about 1 hour. It is neither stored nor logged. |
| expire_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-application-v1-SetEnvironmentSuspendedRequest"></a>

### SetEnvironmentSuspendedRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| cluster_id | [string](#string) |  | Same as GetEnvironmentStatusRequest.cluster_id. The value held by the caller (Project Service). |
| suspended | [bool](#bool) |  |  |






<a name="paas-application-v1-SetEnvironmentSuspendedResponse"></a>

### SetEnvironmentSuspendedResponse







<a name="paas-application-v1-VerifyApplicationOwnershipRequest"></a>

### VerifyApplicationOwnershipRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| application_id | [string](#string) |  |  |






<a name="paas-application-v1-VerifyApplicationOwnershipResponse"></a>

### VerifyApplicationOwnershipResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| cluster_id | [string](#string) |  | cluster_id is the workload cluster the Application&#39;s Project lives on (ADR-0097). IAM uses it to bind the workload to that cluster&#39;s issuer. |






<a name="paas-application-v1-VerifyJobOwnershipRequest"></a>

### VerifyJobOwnershipRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| job_id | [string](#string) |  |  |






<a name="paas-application-v1-VerifyJobOwnershipResponse"></a>

### VerifyJobOwnershipResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| cluster_id | [string](#string) |  | cluster_id is the workload cluster the Job&#39;s Project lives on (ADR-0097). IAM uses it to bind the workload to that cluster&#39;s issuer. |





 

 

 


<a name="paas-application-v1-ApplicationPlatformService"></a>

### ApplicationPlatformService
ApplicationPlatformService is an internal RPC called only by other platform services.
It is served on application-admin&#39;s internal-only listener (the same as ServiceOperatorService)
and is not exposed on the public Traefik entrypoint. Authorization is the trusted_system_service
claim. VerifyApplicationOwnership is read-only and does not use the caller&#39;s identity, so an
Operator can call it too (ADR-0127). MintGitHubInstallationToken returns a credential, so only
the trusted_system_service claim is accepted.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| VerifyApplicationOwnership | [VerifyApplicationOwnershipRequest](#paas-application-v1-VerifyApplicationOwnershipRequest) | [VerifyApplicationOwnershipResponse](#paas-application-v1-VerifyApplicationOwnershipResponse) | Verifies that the Application actually exists in the given Project and Environment. IAM uses it when creating a WorkloadIdentityBinding, to guarantee that the subject being bound belongs to an Application of the caller&#39;s Project (ADR-0063). NOT_FOUND if it does not exist or the Project/Environment does not match. |
| VerifyJobOwnership | [VerifyJobOwnershipRequest](#paas-application-v1-VerifyJobOwnershipRequest) | [VerifyJobOwnershipResponse](#paas-application-v1-VerifyJobOwnershipResponse) | Verifies that the Job actually exists in the given Project and Environment. IAM uses it when creating a Job&#39;s WorkloadIdentityBinding, to guarantee that the subject being bound belongs to a Job of the caller&#39;s Project (ADR-0063, ADR-0085). NOT_FOUND if it does not exist or the Project/Environment does not match. |
| MintGitHubInstallationToken | [MintGitHubInstallationTokenRequest](#paas-application-v1-MintGitHubInstallationTokenRequest) | [MintGitHubInstallationTokenResponse](#paas-application-v1-MintGitHubInstallationTokenResponse) | Issues a read-only installation token limited to that one repository, from a GitCredential of the github-app kind (ADR-0121). build-controller calls it just before creating a Build Pod. Only this service&#39;s process holds the App private key. The token is issued after checking that the GitCredential&#39;s Project matches and the installation is Active. Failures are returned as FAILED_PRECONDITION (installation Suspended/Deleted, repository excluded, GitHub App not configured), NOT_FOUND (no such GitCredential) or UNAVAILABLE (temporary GitHub outage; retryable). |
| GetEnvironmentStatus | [GetEnvironmentStatusRequest](#paas-application-v1-GetEnvironmentStatusRequest) | [GetEnvironmentStatusResponse](#paas-application-v1-GetEnvironmentStatusResponse) | Returns the Environment CRD conditions as the common ResourceStatus (DES-17, IMP-44). Project Service calls it to fill in status of GetEnvironment/ListEnvironments. An Environment without a CRD is IN_PROGRESS/AwaitingProvisioning. NOT_FOUND if the CRD belongs to another Project. |
| SetEnvironmentSuspended | [SetEnvironmentSuspendedRequest](#paas-application-v1-SetEnvironmentSuspendedRequest) | [SetEnvironmentSuspendedResponse](#paas-application-v1-SetEnvironmentSuspendedResponse) | Sets Environment.spec.suspended to stop / resume the Applications, Functions and Jobs of that Environment (DES-20). Project Service calls it to stop them on a Project deletion request and resume them on undelete. Idempotent. Workloads that a user stopped individually stay stopped even after resume. An Environment without a CRD yet has no workloads, so it succeeds without doing anything. NOT_FOUND if the CRD belongs to another Project. |
| FindWorkloadsUsingImage | [FindWorkloadsUsingImageRequest](#paas-application-v1-FindWorkloadsUsingImageRequest) | [FindWorkloadsUsingImageResponse](#paas-application-v1-FindWorkloadsUsingImageResponse) | Returns the running workloads (Releases that are Pending, RollingOut or Active, and FunctionVersions that are Pending or Ready) and the Jobs, across all workload clusters of the Project, that use images of the given repository (and digest, if given). Registry Service calls it before DeleteTag / DeleteRepository to refuse deleting images that are in use. Superseded ones are not included (rollback targets are not protected). The server scans all clusters, so the caller does not need to know them. If a cluster is unreachable, it fails with UNAVAILABLE so that no use is missed (refusing is preferred over allowing the deletion). Only images placed in the Project&#39;s registry namespace are covered; external images (source.type=image) are not included. |

 



<a name="paas_application_v1_application_platform_admin-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/application/v1/application_platform_admin.proto



<a name="paas-application-v1-ListOrphanedResourcesRequest"></a>

### ListOrphanedResourcesRequest







<a name="paas-application-v1-ListOrphanedResourcesResponse"></a>

### ListOrphanedResourcesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| resources | [OrphanedResource](#paas-application-v1-OrphanedResource) | repeated | resources lists at most the server&#39;s cap of orphans, ordered by kind, then cluster, then namespace, then name. counts is complete even when truncated. |
| counts | [OrphanKindCount](#paas-application-v1-OrphanKindCount) | repeated | counts has one entry per reported kind, including kinds with zero orphans. |
| truncated | [bool](#bool) |  | truncated is true when more orphans exist than resources holds. |
| check_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| unreachable_cluster_ids | [string](#string) | repeated | unreachable_cluster_ids names the workload clusters that could not be listed. Their CRDs are absent from resources and counts, so when this is non-empty the result is partial and an empty resources does not mean &#34;no orphans&#34;. The RPC still fails when no cluster could be listed. |






<a name="paas-application-v1-OrphanKindCount"></a>

### OrphanKindCount



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| kind | [string](#string) |  |  |
| count | [int32](#int32) |  |  |






<a name="paas-application-v1-OrphanedResource"></a>

### OrphanedResource



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| kind | [string](#string) |  | kind is the CRD kind: Environment, Application, Build, Release, ConfigRevision, Job, Database, Function, KVStore, Volume, Workspace or CustomDomain. |
| name | [string](#string) |  |  |
| namespace | [string](#string) |  | namespace is empty for the cluster-scoped Environment. |
| cluster_id | [string](#string) |  | cluster_id is the workload cluster holding the CRD; empty in a single-cluster setup. |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| project_missing | [bool](#bool) |  | At least one of these is true: which owner Project Service no longer has. |
| environment_missing | [bool](#bool) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |





 

 

 


<a name="paas-application-v1-ApplicationPlatformAdminService"></a>

### ApplicationPlatformAdminService
ApplicationPlatformAdminService is the Operator-or-trusted-system-service surface of
application-admin (ADR-0082 Decision 4). It is separate from
ApplicationPlatformService, which only trusted system services call, so each
service has exactly one guard. Operator Console reaches it through the
internal Traefik entrypoint; it is never routed on the public one. Guarded by
the is_operator claim alone (ADR-0023: no CheckPermission).

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListOrphanedResources | [ListOrphanedResourcesRequest](#paas-application-v1-ListOrphanedResourcesRequest) | [ListOrphanedResourcesResponse](#paas-application-v1-ListOrphanedResourcesResponse) | ListOrphanedResources compares the Project/Environment ids stamped on every workload cluster&#39;s CRDs with Project Service and returns the CRDs whose Project or Environment no longer exists (or is deleted). It only reports: removal stays an operator decision (ADR-0082). The check runs on demand, so a failure (Project Service, or every cluster, unreachable) is an error, never an empty list that would read as &#34;no orphans&#34;. One unreachable cluster is named in unreachable_cluster_ids and the others are reported. |

 



<a name="paas_audit_v1_audit_platform-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/audit/v1/audit_platform.proto



<a name="paas-audit-v1-ArchiveBucket"></a>

### ArchiveBucket



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| bucket_name | [string](#string) |  | Logical name on Storage (RetentionPolicy.archive_bucket). |






<a name="paas-audit-v1-GetPlatformAuditEventRequest"></a>

### GetPlatformAuditEventRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| audit_event_id | [string](#string) |  |  |






<a name="paas-audit-v1-ListArchiveBucketsRequest"></a>

### ListArchiveBucketsRequest







<a name="paas-audit-v1-ListArchiveBucketsResponse"></a>

### ListArchiveBucketsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| buckets | [ArchiveBucket](#paas-audit-v1-ArchiveBucket) | repeated |  |






<a name="paas-audit-v1-ListPlatformAuditEventsRequest"></a>

### ListPlatformAuditEventsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| end_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| actor_id | [string](#string) |  |  |
| actor_type | [ActorType](#paas-audit-v1-ActorType) |  |  |
| action | [string](#string) |  |  |
| resource_type | [string](#string) |  |  |
| resource_id | [string](#string) |  |  |
| outcome | [Outcome](#paas-audit-v1-Outcome) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-audit-v1-ListPlatformAuditEventsResponse"></a>

### ListPlatformAuditEventsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| events | [AuditEvent](#paas-audit-v1-AuditEvent) | repeated |  |
| next_page_token | [string](#string) |  |  |





 

 

 


<a name="paas-audit-v1-AuditPlatformAdminService"></a>

### AuditPlatformAdminService
audit-log-design.md section 3.4 and chapter 5. Queries for Operators and trusted system services
(the same pattern as IamPlatformAdminService of ADR-0023). Exposed by cmd/audit-admin, but only
on an internal route that is not reachable externally (ForwardAuth with AuthN only). The guard is
the is_operator claim of the access token (ADR-0049) or the trusted system service claim; without
either, the result is PermissionDenied.

It takes no project_id argument. It covers only platform-scope events under the fixed ID of the
internal Project (logins, Operator permission management, internal SAs), and there is no path
through which tenant data can be retrieved.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListPlatformAuditEvents | [ListPlatformAuditEventsRequest](#paas-audit-v1-ListPlatformAuditEventsRequest) | [ListPlatformAuditEventsResponse](#paas-audit-v1-ListPlatformAuditEventsResponse) |  |
| GetPlatformAuditEvent | [GetPlatformAuditEventRequest](#paas-audit-v1-GetPlatformAuditEventRequest) | [AuditEvent](#paas-audit-v1-AuditEvent) |  |
| ListArchiveBuckets | [ListArchiveBucketsRequest](#paas-audit-v1-ListArchiveBucketsRequest) | [ListArchiveBucketsResponse](#paas-audit-v1-ListArchiveBucketsResponse) | List of (project_id, archive destination bucket name) for Projects that have archiving enabled. The off-cluster replication Job (OPS-03, ADR-0137) uses it to enumerate the tenant buckets to replicate. It returns neither bucket contents nor credentials (Storage issues read credentials per bucket, which keeps the ADR-0051 property that audit itself cannot read the archive). The number of entries is bounded by the number of Projects with archiving enabled, so there is no paging. |

 



<a name="paas_database_v1_database_platform_admin-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/database/v1/database_platform_admin.proto



<a name="paas-database-v1-DatabaseSummary"></a>

### DatabaseSummary



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| database_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| cluster_id | [string](#string) |  | cluster_id is the workload cluster holding the Database. |
| display_name | [string](#string) |  |  |
| version | [string](#string) |  |  |
| plan | [DatabasePlan](#paas-database-v1-DatabasePlan) |  |  |
| storage_gb | [int32](#int32) |  |  |
| high_availability | [bool](#bool) |  |  |
| suspended | [bool](#bool) |  |  |
| phase | [paas.common.v1.ResourcePhase](#paas-common-v1-ResourcePhase) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-database-v1-ForceStopDatabaseRequest"></a>

### ForceStopDatabaseRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| database_id | [string](#string) |  |  |
| reason | [string](#string) |  | reason is required (non-blank). It is recorded in the owning Project&#39;s audit log so the tenant can see why an Operator stopped its Database. |






<a name="paas-database-v1-ForceStopDatabaseResponse"></a>

### ForceStopDatabaseResponse







<a name="paas-database-v1-ListDatabasesAcrossProjectsRequest"></a>

### ListDatabasesAcrossProjectsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  | project_id is optional: only Databases of this Project. |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  | page_token is the opaque cursor from a previous response; omit it for the first page. |






<a name="paas-database-v1-ListDatabasesAcrossProjectsResponse"></a>

### ListDatabasesAcrossProjectsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| databases | [DatabaseSummary](#paas-database-v1-DatabaseSummary) | repeated |  |
| next_page_token | [string](#string) |  |  |





 

 

 


<a name="paas-database-v1-DatabasePlatformAdminService"></a>

### DatabasePlatformAdminService
DatabasePlatformAdminService is the Operator-or-trusted-system-service surface of database-admin
(database-service-design.md 5.1). Like ApplicationPlatformAdminService it is
reached through the internal Traefik entrypoint only and is guarded by the
is_operator claim alone (ADR-0023: no CheckPermission).

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListDatabasesAcrossProjects | [ListDatabasesAcrossProjectsRequest](#paas-database-v1-ListDatabasesAcrossProjectsRequest) | [ListDatabasesAcrossProjectsResponse](#paas-database-v1-ListDatabasesAcrossProjectsResponse) | ListDatabasesAcrossProjects lists Databases of every Project on every workload cluster, optionally narrowed to one Project, for capacity and abuse review. A cluster that cannot be reached is an error, never a silently shorter list. |
| ForceStopDatabase | [ForceStopDatabaseRequest](#paas-database-v1-ForceStopDatabaseRequest) | [ForceStopDatabaseResponse](#paas-database-v1-ForceStopDatabaseResponse) | ForceStopDatabase hibernates a Database regardless of the owner&#39;s wishes (abuse or capacity response). The owner can start it again. |

 



<a name="paas_function_v1_function_platform-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/function/v1/function_platform.proto



<a name="paas-function-v1-VerifyFunctionOwnershipRequest"></a>

### VerifyFunctionOwnershipRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| function_id | [string](#string) |  |  |






<a name="paas-function-v1-VerifyFunctionOwnershipResponse"></a>

### VerifyFunctionOwnershipResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| cluster_id | [string](#string) |  | cluster_id is the workload cluster the Function&#39;s Project lives on (ADR-0097). IAM uses it to bind the workload to that cluster&#39;s issuer. |





 

 

 


<a name="paas-function-v1-FunctionPlatformService"></a>

### FunctionPlatformService
FunctionPlatformService is an internal RPC called only by other platform services.
It is served on function-admin&#39;s internal-only listener (the same as ServiceOperatorService)
and is not exposed on the public Traefik entrypoint. Only the trusted_system_service claim is authorized.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| VerifyFunctionOwnership | [VerifyFunctionOwnershipRequest](#paas-function-v1-VerifyFunctionOwnershipRequest) | [VerifyFunctionOwnershipResponse](#paas-function-v1-VerifyFunctionOwnershipResponse) | Verifies that the Function actually exists in the given Project and Environment. IAM uses it when creating a WorkloadIdentityBinding, to guarantee that the subject being bound belongs to a Function of the caller&#39;s Project (ADR-0063). NOT_FOUND if it does not exist or the Project/Environment does not match. |

 



<a name="paas_function_v1_function_platform_admin-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/function/v1/function_platform_admin.proto



<a name="paas-function-v1-FunctionSummary"></a>

### FunctionSummary



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| function_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| environment_id | [string](#string) |  |  |
| cluster_id | [string](#string) |  | cluster_id is the workload cluster holding the Function; empty in a single-cluster setup. |
| name | [string](#string) |  |  |
| hostname | [string](#string) |  |  |
| invocation_auth | [string](#string) |  | invocation_auth is &#34;IAM&#34; or &#34;PUBLIC&#34;. |
| active_version_ref | [string](#string) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-function-v1-ListFunctionsAcrossProjectsRequest"></a>

### ListFunctionsAcrossProjectsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-function-v1-ListFunctionsAcrossProjectsResponse"></a>

### ListFunctionsAcrossProjectsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| functions | [FunctionSummary](#paas-function-v1-FunctionSummary) | repeated |  |
| next_page_token | [string](#string) |  |  |





 

 

 


<a name="paas-function-v1-FunctionPlatformAdminService"></a>

### FunctionPlatformAdminService
FunctionPlatformAdminService is the Operator-or-trusted-system-service surface of function-admin
(cross-project views, function-design.md chapter 6). Like ApplicationPlatformAdminService
it is reached through the internal Traefik entrypoint only and is guarded by
the is_operator claim alone (ADR-0023: no CheckPermission).

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListFunctionsAcrossProjects | [ListFunctionsAcrossProjectsRequest](#paas-function-v1-ListFunctionsAcrossProjectsRequest) | [ListFunctionsAcrossProjectsResponse](#paas-function-v1-ListFunctionsAcrossProjectsResponse) | ListFunctionsAcrossProjects lists Functions of every Project on every workload cluster, optionally narrowed to one Project, for capacity and abuse review. A cluster that cannot be reached is an error, never a silently shorter list. |

 



<a name="paas_serviceoperator_v1_service_operator-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/serviceoperator/v1/service_operator.proto



<a name="paas-serviceoperator-v1-DescribeCatalogRequest"></a>

### DescribeCatalogRequest







<a name="paas-serviceoperator-v1-DescribeCatalogResponse"></a>

### DescribeCatalogResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| permissions | [PermissionSpec](#paas-serviceoperator-v1-PermissionSpec) | repeated |  |
| predefined_roles | [PredefinedRoleSpec](#paas-serviceoperator-v1-PredefinedRoleSpec) | repeated |  |
| lifecycle | [ServiceLifecycleSpec](#paas-serviceoperator-v1-ServiceLifecycleSpec) |  | lifecycle is the service&#39;s enablement/dependency/deletion declaration (ADR-0075). IAM stores it in trusted_system_services and Project Service derives enable/disable checks and the deletion order from it. |






<a name="paas-serviceoperator-v1-OnEnvironmentDeletedRequest"></a>

### OnEnvironmentDeletedRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| environment_id | [string](#string) |  |  |
| project_id | [string](#string) |  |  |
| cluster_id | [string](#string) |  | The Project&#39;s workload cluster, which holds the Environment&#39;s Namespace (ADR-0097). A service that cannot look the placement up itself asks only this cluster. |






<a name="paas-serviceoperator-v1-OnEnvironmentDeletedResponse"></a>

### OnEnvironmentDeletedResponse







<a name="paas-serviceoperator-v1-OnProjectDeletedRequest"></a>

### OnProjectDeletedRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| cluster_id | [string](#string) |  | The Project&#39;s workload cluster, which holds everything it runs (ADR-0097). A service with state in a cluster asks only this one. |






<a name="paas-serviceoperator-v1-OnProjectDeletedResponse"></a>

### OnProjectDeletedResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| status | [OnProjectDeletedResponse.Status](#paas-serviceoperator-v1-OnProjectDeletedResponse-Status) |  |  |
| reason | [string](#string) |  | reason is set when status is STATUS_FAILED. |






<a name="paas-serviceoperator-v1-OnProjectServiceEnabledRequest"></a>

### OnProjectServiceEnabledRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-serviceoperator-v1-OnProjectServiceEnabledResponse"></a>

### OnProjectServiceEnabledResponse







<a name="paas-serviceoperator-v1-OnTaskClosedRequest"></a>

### OnTaskClosedRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| task_id | [string](#string) |  |  |
| cluster_id | [string](#string) |  | The Project&#39;s workload cluster, which holds everything it runs (ADR-0097). A service with state in a cluster asks only this one. |






<a name="paas-serviceoperator-v1-OnTaskClosedResponse"></a>

### OnTaskClosedResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| status | [OnTaskClosedResponse.Status](#paas-serviceoperator-v1-OnTaskClosedResponse-Status) |  |  |
| reason | [string](#string) |  |  |






<a name="paas-serviceoperator-v1-PermissionSpec"></a>

### PermissionSpec



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| tier | [PermissionTier](#paas-serviceoperator-v1-PermissionTier) |  |  |






<a name="paas-serviceoperator-v1-PredefinedRoleSpec"></a>

### PredefinedRoleSpec



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| permission_keys | [string](#string) | repeated |  |






<a name="paas-serviceoperator-v1-ServiceDependency"></a>

### ServiceDependency
ServiceDependency is one edge of the service dependency graph (ADR-0075
Decision 5). Value names are prefixed (KIND_*) to satisfy buf lint&#39;s
ENUM_VALUE_PREFIX; they correspond to the ADR&#39;s HARD/SOFT.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  |  |
| kind | [ServiceDependency.Kind](#paas-serviceoperator-v1-ServiceDependency-Kind) |  |  |






<a name="paas-serviceoperator-v1-ServiceLifecycleSpec"></a>

### ServiceLifecycleSpec



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| enablement | [Enablement](#paas-serviceoperator-v1-Enablement) |  |  |
| depends_on | [ServiceDependency](#paas-serviceoperator-v1-ServiceDependency) | repeated |  |
| handles_project_deletion | [bool](#bool) |  | handles_project_deletion: whether the service implements OnProjectDeleted. |
| grantable_roles | [string](#string) | repeated | grantable_roles lists the predefined roles this service may grant to its own service group with IamPlatformAdminService.GrantRoleToServiceGroup (ADR-0098), or to a Project&#39;s own Project agent with GrantRoleToProjectAgent (ADR-0132). IAM stores the declaration without interpreting it and rejects any other role. |
| description | [string](#string) |  | description is a one-line, human-readable summary of what the service does. The tenant Services page and the Operator Console show it as declared, so it is the single place a service&#39;s blurb is written. |





 


<a name="paas-serviceoperator-v1-Enablement"></a>

### Enablement


| Name | Number | Description |
| ---- | ------ | ----------- |
| ENABLEMENT_UNSPECIFIED | 0 |  |
| ENABLEMENT_ALWAYS_ON | 1 | ALWAYS_ON: enabled for every project, outside EnableService&#39;s scope. |
| ENABLEMENT_OPT_IN | 2 | OPT_IN: each project enables it with EnableService (ADR-0030). |



<a name="paas-serviceoperator-v1-OnProjectDeletedResponse-Status"></a>

### OnProjectDeletedResponse.Status


| Name | Number | Description |
| ---- | ------ | ----------- |
| STATUS_UNSPECIFIED | 0 |  |
| STATUS_DONE | 1 |  |
| STATUS_IN_PROGRESS | 2 |  |
| STATUS_FAILED | 3 |  |



<a name="paas-serviceoperator-v1-OnTaskClosedResponse-Status"></a>

### OnTaskClosedResponse.Status


| Name | Number | Description |
| ---- | ------ | ----------- |
| STATUS_UNSPECIFIED | 0 |  |
| STATUS_DONE | 1 |  |
| STATUS_IN_PROGRESS | 2 |  |
| STATUS_FAILED | 3 | FAILED: the service refuses until a user changes something. reason is shown to the Project&#39;s users, so it must not name internals. Any other failure is an RPC error. |



<a name="paas-serviceoperator-v1-PermissionTier"></a>

### PermissionTier


| Name | Number | Description |
| ---- | ------ | ----------- |
| PERMISSION_TIER_UNSPECIFIED | 0 |  |
| PERMISSION_TIER_READER | 1 |  |
| PERMISSION_TIER_WRITER | 2 |  |
| PERMISSION_TIER_ADMIN | 3 |  |



<a name="paas-serviceoperator-v1-ServiceDependency-Kind"></a>

### ServiceDependency.Kind


| Name | Number | Description |
| ---- | ------ | ----------- |
| KIND_UNSPECIFIED | 0 |  |
| KIND_HARD | 1 | HARD: the service cannot provide its main function without it. |
| KIND_SOFT | 2 | SOFT: needed only for a particular configuration; affects deletion order only, never enable/disable. |
| KIND_CLEANUP | 3 | CLEANUP: like SOFT, but while this service is enabled for a project the target&#39;s OnProjectDeleted also runs when the target itself is not. It is for a service that works inside resources the target owns (Application owns the Environments), so the target&#39;s cleanup is what removes them. Never affects enable/disable. |


 

 


<a name="paas-serviceoperator-v1-ServiceOperatorService"></a>

### ServiceOperatorService
ServiceOperatorService (ADR-0029/ADR-0030) is a standard contract every
cataloged service implements on its own internal-only surface (same
network-boundary protection as IamPlatformAdminService, ADR-0022) so that
IAM/Project Service can reach it by name without ever importing that
service&#39;s Go package. The caller (IAM for DescribeCatalog, Project
Service for OnProjectServiceEnabled) is always itself a registered
trusted system service or Operator - implementations guard every RPC here
with pkg/caller, which checks that from the access token&#39;s platform status
claims (is_operator / trusted_system_service, ADR-0049) - no IAM lookup.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| DescribeCatalog | [DescribeCatalogRequest](#paas-serviceoperator-v1-DescribeCatalogRequest) | [DescribeCatalogResponse](#paas-serviceoperator-v1-DescribeCatalogResponse) | DescribeCatalog returns this service&#39;s own permission/predefined-role catalog declaration (services/&lt;svc&gt;/permissions.go&#39;s PermissionSpecs/ PredefinedRoleSpecs, unmarshaled to wire form). IAM calls this from InitializeServiceCatalog (IamPlatformAdminService) and registers the result via RegisterPermission/RegisterPredefinedRole - the service itself never needs its own IAM client credentials to appear in IAM&#39;s catalog. |
| OnProjectServiceEnabled | [OnProjectServiceEnabledRequest](#paas-serviceoperator-v1-OnProjectServiceEnabledRequest) | [OnProjectServiceEnabledResponse](#paas-serviceoperator-v1-OnProjectServiceEnabledResponse) | OnProjectServiceEnabled notifies a service that a project has enabled it (Project Service&#39;s EnableService, ADR-0030). The service is expected to respond by granting its service group whatever RoleBinding it needs within project_id, via IAM&#39;s GrantRoleToServiceGroup (ADR-0098) - the self-granting pattern ADR-0025 originally described, rather than Project Service or IAM deciding on the service&#39;s behalf which role it gets. |
| OnProjectDeleted | [OnProjectDeletedRequest](#paas-serviceoperator-v1-OnProjectDeletedRequest) | [OnProjectDeletedResponse](#paas-serviceoperator-v1-OnProjectDeletedResponse) | OnProjectDeleted asks a service to clean up everything it holds for project_id (ADR-0074/ADR-0075 Decision 3). Called repeatedly by Project Service&#39;s deletion cascade once the project reaches DELETING: it MUST be idempotent, and a repeated call doubles as polling - the service answers DONE, IN_PROGRESS (work still running) or FAILED (with a reason). Only services that declare lifecycle.handles_project_deletion=true are called; the rest may leave this Unimplemented. |
| OnEnvironmentDeleted | [OnEnvironmentDeletedRequest](#paas-serviceoperator-v1-OnEnvironmentDeletedRequest) | [OnEnvironmentDeletedResponse](#paas-serviceoperator-v1-OnEnvironmentDeletedResponse) | OnEnvironmentDeleted tells a service that one Environment was deleted on its own (Project Service&#39;s DeleteEnvironment, ADR-0068), so it can remove what it holds for environment_id. Called before the Environment row is removed and MUST be idempotent: a failed call leaves the Environment in place so the caller can retry. Only services that hold per-Environment state implement it (Database, told first, settles its Databases; Application removes the Environment CRD and Namespace, told last); the rest leave it Unimplemented. DeleteProject does not call it - it uses OnProjectDeleted. |
| OnTaskClosed | [OnTaskClosedRequest](#paas-serviceoperator-v1-OnTaskClosedRequest) | [OnTaskClosedResponse](#paas-serviceoperator-v1-OnTaskClosedResponse) | OnTaskClosed asks a service to delete what task_id owns in project_id (ADR-0157). Project Service calls it while a Task is closing, until the answer is DONE, so it MUST be idempotent. Only the services whose resources can be created with a task_id implement it. |

 



<a name="paas_iam_v1_iam_platform_admin-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/iam/v1/iam_platform_admin.proto



<a name="paas-iam-v1-CheckClusterTokenTrustRequest"></a>

### CheckClusterTokenTrustRequest
ResolveProjectAgentRequest carries the Pod&#39;s ServiceAccount token that the
kubelet credential provider presented (ADR-0132). Never log it.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| token | [string](#string) |  | A cluster&#39;s ServiceAccount token issued with the check-only audience. |






<a name="paas-iam-v1-CheckClusterTokenTrustResponse"></a>

### CheckClusterTokenTrustResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| cluster_id | [string](#string) |  |  |
| subject | [string](#string) |  |  |






<a name="paas-iam-v1-CheckRevokedMcpClientsRequest"></a>

### CheckRevokedMcpClientsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| clients | [UserMcpClient](#paas-iam-v1-UserMcpClient) | repeated | At most 500. |






<a name="paas-iam-v1-CheckRevokedMcpClientsResponse"></a>

### CheckRevokedMcpClientsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| revoked | [UserMcpClient](#paas-iam-v1-UserMcpClient) | repeated |  |






<a name="paas-iam-v1-CheckUserRequest"></a>

### CheckUserRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| principal_id | [string](#string) |  |  |






<a name="paas-iam-v1-CheckUserResponse"></a>

### CheckUserResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| is_user | [bool](#bool) |  |  |






<a name="paas-iam-v1-CreateAccessRequestRequest"></a>

### CreateAccessRequestRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| requested_role_id | [string](#string) |  |  |
| reason | [string](#string) |  |  |






<a name="paas-iam-v1-CreateIdentityProviderRequest"></a>

### CreateIdentityProviderRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| identity_provider_id | [string](#string) |  |  |
| type | [string](#string) |  |  |
| display_name | [string](#string) |  |  |
| issuer | [string](#string) |  |  |
| base_url | [string](#string) |  |  |
| client_id | [string](#string) |  |  |
| client_secret | [string](#string) |  | Write-only. |
| scopes | [string](#string) | repeated |  |
| enabled | [bool](#bool) |  |  |






<a name="paas-iam-v1-CreateInternalServiceAccountRequest"></a>

### CreateInternalServiceAccountRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  | An empty string is rejected |






<a name="paas-iam-v1-CreateInternalServiceAccountResponse"></a>

### CreateInternalServiceAccountResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_account | [ServiceAccount](#paas-iam-v1-ServiceAccount) |  |  |
| client_secret | [string](#string) |  | Non-empty only on new creation. Hydra/IAM return client_secret only once at issue time, so it is empty when an existing ServiceAccount is detected again (already_existed=true). |
| already_existed | [bool](#bool) |  |  |
| hydra_client_id | [string](#string) |  | Value the caller should set in PROJECT_ADMIN_HYDRA_CLIENT_ID (when called with name=&#34;project-service&#34;). It is different from ServiceAccount.id (id is the row ID on the IAM side; this is Hydra&#39;s client_id), and mixing them up makes Hydra return invalid_client. Unlike client_secret it is not a one-time value, so it is returned on reruns with already_existed=true as well. Registering this value as trusted in trusted_system_services requires a separate call to RegisterTrustedSystemService (ADR-0025). |






<a name="paas-iam-v1-DeactivateUserRequest"></a>

### DeactivateUserRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| user_id | [string](#string) |  |  |






<a name="paas-iam-v1-DeactivateUserResponse"></a>

### DeactivateUserResponse







<a name="paas-iam-v1-DeleteIdentityProviderRequest"></a>

### DeleteIdentityProviderRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| identity_provider_id | [string](#string) |  |  |






<a name="paas-iam-v1-DeleteIdentityProviderResponse"></a>

### DeleteIdentityProviderResponse







<a name="paas-iam-v1-GetAppliedProjectServicesRequest"></a>

### GetAppliedProjectServicesRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-iam-v1-GetAppliedProjectServicesResponse"></a>

### GetAppliedProjectServicesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| found | [bool](#bool) |  | If false, nothing has been received yet for that Project. |
| services_version | [int64](#int64) |  |  |






<a name="paas-iam-v1-GetTrustedSystemServiceByNameRequest"></a>

### GetTrustedSystemServiceByNameRequest
GetTrustedSystemServiceByName is the message equivalent of a lookup RPC for EnableService of
Project Service and others to resolve operator_endpoint from service_name.
The registry itself is added to IamPlatformAdminService as RPCs
(see the rpc declarations below).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  |  |






<a name="paas-iam-v1-GrantOperatorRequest"></a>

### GrantOperatorRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| user_id | [string](#string) |  |  |






<a name="paas-iam-v1-GrantOperatorResponse"></a>

### GrantOperatorResponse







<a name="paas-iam-v1-GrantProjectAdminRoleRequest"></a>

### GrantProjectAdminRoleRequest
GrantProjectAdminRole (ADR-0031) has no role_id: the id of the &#34;admin&#34; basic role is resolved by
the handler with catalog.GetRoleByName, so this request type is defined separately from
CreateRoleBindingRequest (which includes role_id, for CreateTrustedRoleBinding).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| principal | [Principal](#paas-iam-v1-Principal) |  |  |






<a name="paas-iam-v1-GrantRoleToProjectAgentRequest"></a>

### GrantRoleToProjectAgentRequest
GrantRoleToProjectAgentRequest carries no principal: the grantee is always the
Project&#39;s own agent, derived from project_id (ADR-0132).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| role_name | [string](#string) |  |  |






<a name="paas-iam-v1-GrantRoleToServiceGroupRequest"></a>

### GrantRoleToServiceGroupRequest
GrantRoleToServiceGroupRequest carries no principal: the grantee is always the
service group of the authenticated caller (ADR-0098).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| role_name | [string](#string) |  |  |






<a name="paas-iam-v1-IdentityProvider"></a>

### IdentityProvider



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| identity_provider_id | [string](#string) |  |  |
| type | [string](#string) |  | &#34;oidc&#34; or &#34;github&#34;. |
| display_name | [string](#string) |  |  |
| issuer | [string](#string) |  | oidc only. |
| base_url | [string](#string) |  | github only (GitHub Enterprise Server). |
| client_id | [string](#string) |  |  |
| scopes | [string](#string) | repeated |  |
| enabled | [bool](#bool) |  |  |
| source | [string](#string) |  | &#34;config&#34; (seeded at startup, cannot be edited or deleted) or &#34;api&#34;. |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| update_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| client_secret | [string](#string) |  | Used only as input to the update request. Not included in responses. |
| etag | [string](#string) |  | Version at the time of reading. Return it in resource.etag for UpdateIdentityProvider (required, ADR-0130). |






<a name="paas-iam-v1-InitializeServiceCatalogRequest"></a>

### InitializeServiceCatalogRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  |  |






<a name="paas-iam-v1-InitializeServiceCatalogResponse"></a>

### InitializeServiceCatalogResponse







<a name="paas-iam-v1-JoinServiceGroupRequest"></a>

### JoinServiceGroupRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_account_id | [string](#string) |  |  |
| service | [string](#string) |  | Service name (for example &#34;registry&#34;). The group name is &lt;service&gt;-controllers. |






<a name="paas-iam-v1-JoinServiceGroupResponse"></a>

### JoinServiceGroupResponse







<a name="paas-iam-v1-LeaveServiceGroupRequest"></a>

### LeaveServiceGroupRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_account_id | [string](#string) |  |  |
| service | [string](#string) |  |  |






<a name="paas-iam-v1-LeaveServiceGroupResponse"></a>

### LeaveServiceGroupResponse







<a name="paas-iam-v1-ListAllUsersRequest"></a>

### ListAllUsersRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListIdentityProvidersRequest"></a>

### ListIdentityProvidersRequest







<a name="paas-iam-v1-ListIdentityProvidersResponse"></a>

### ListIdentityProvidersResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| providers | [IdentityProvider](#paas-iam-v1-IdentityProvider) | repeated |  |






<a name="paas-iam-v1-ListInternalServiceAccountsRequest"></a>

### ListInternalServiceAccountsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListInternalServiceAccountsResponse"></a>

### ListInternalServiceAccountsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_accounts | [ServiceAccount](#paas-iam-v1-ServiceAccount) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListOperatorsRequest"></a>

### ListOperatorsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListOperatorsResponse"></a>

### ListOperatorsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| user_ids | [string](#string) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListPlatformAccessRequestsRequest"></a>

### ListPlatformAccessRequestsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListProjectServiceAccountsRequest"></a>

### ListProjectServiceAccountsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListProjectServiceAccountsResponse"></a>

### ListProjectServiceAccountsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_accounts | [ServiceAccount](#paas-iam-v1-ServiceAccount) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListRegisteredServicesRequest"></a>

### ListRegisteredServicesRequest







<a name="paas-iam-v1-ListRegisteredServicesResponse"></a>

### ListRegisteredServicesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| services | [RegisteredService](#paas-iam-v1-RegisteredService) | repeated |  |






<a name="paas-iam-v1-ListTrustedSystemServicesRequest"></a>

### ListTrustedSystemServicesRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ListTrustedSystemServicesResponse"></a>

### ListTrustedSystemServicesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| trusted_system_services | [TrustedSystemService](#paas-iam-v1-TrustedSystemService) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-iam-v1-ReactivateUserRequest"></a>

### ReactivateUserRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| user_id | [string](#string) |  |  |






<a name="paas-iam-v1-ReactivateUserResponse"></a>

### ReactivateUserResponse







<a name="paas-iam-v1-RegisterPermissionRequest"></a>

### RegisterPermissionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service | [string](#string) |  | Name of the providing service, such as &#39;application&#39; or &#39;build&#39; |
| permission_key | [string](#string) |  | Such as &#39;application.deploy&#39;. The &#34;service.action&#34; naming rule is recommended |
| tier | [PermissionTier](#paas-iam-v1-PermissionTier) |  |  |






<a name="paas-iam-v1-RegisterPermissionResponse"></a>

### RegisterPermissionResponse







<a name="paas-iam-v1-RegisterPredefinedRoleRequest"></a>

### RegisterPredefinedRoleRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  | Such as &#39;roles/application.viewer&#39; |
| permission_keys | [string](#string) | repeated |  |






<a name="paas-iam-v1-RegisterTrustedSystemServiceRequest"></a>

### RegisterTrustedSystemServiceRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_account_id | [string](#string) |  |  |
| service_name | [string](#string) |  | service_name/operator_endpoint are optional (ADR-0029/0030): setting them lets this ServiceAccount be treated as a &#34;service that has a catalog / receives enablement notifications&#34;, and it also serves as the only &#34;service name -&gt; endpoint&#34; registry that InitializeServiceCatalog and EnableService of Project Service use to resolve destinations. |
| operator_endpoint | [string](#string) |  |  |
| service_group | [string](#string) |  | service_group is optional (ADR-0098): the name of the service this ServiceAccount belongs to. IAM adds the SA as a member of that service&#39;s group (under the internal project) and makes it the grantee of GrantRoleToServiceGroup. It is a separate attribute from service_name (one per SA and UNIQUE), so that per-cluster SAs (orchestrator-&lt;cluster-id&gt; and so on) can also be gathered into the group of the same service. |






<a name="paas-iam-v1-RegisterTrustedSystemServiceResponse"></a>

### RegisterTrustedSystemServiceResponse







<a name="paas-iam-v1-RegisteredService"></a>

### RegisteredService



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  |  |
| operator_endpoint | [string](#string) |  |  |
| lifecycle | [paas.serviceoperator.v1.ServiceLifecycleSpec](#paas-serviceoperator-v1-ServiceLifecycleSpec) |  |  |






<a name="paas-iam-v1-RemovePrincipalFromOrganizationRequest"></a>

### RemovePrincipalFromOrganizationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| organization_id | [string](#string) |  |  |
| principal_id | [string](#string) |  |  |






<a name="paas-iam-v1-RemovePrincipalFromOrganizationResponse"></a>

### RemovePrincipalFromOrganizationResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| affected_project_count | [int32](#int32) |  | Number of Projects from which access was removed. |






<a name="paas-iam-v1-ResolveProjectAgentRequest"></a>

### ResolveProjectAgentRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| token | [string](#string) |  |  |






<a name="paas-iam-v1-ResolveProjectAgentResponse"></a>

### ResolveProjectAgentResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| principal | [string](#string) |  | project-agent:&lt;project_id&gt;. Pass it as the CheckPermission principal. |
| project_id | [string](#string) |  |  |
| cluster_id | [string](#string) |  |  |
| namespace | [string](#string) |  | Where the principal was derived from, for the audit log. |
| service_account | [string](#string) |  |  |






<a name="paas-iam-v1-RevokeOperatorRequest"></a>

### RevokeOperatorRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| user_id | [string](#string) |  |  |






<a name="paas-iam-v1-RevokeOperatorResponse"></a>

### RevokeOperatorResponse







<a name="paas-iam-v1-RevokeTrustedSystemServiceRequest"></a>

### RevokeTrustedSystemServiceRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_account_id | [string](#string) |  |  |






<a name="paas-iam-v1-RevokeTrustedSystemServiceResponse"></a>

### RevokeTrustedSystemServiceResponse







<a name="paas-iam-v1-RotateServiceAccountSecretRequest"></a>

### RotateServiceAccountSecretRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_account_id | [string](#string) |  |  |






<a name="paas-iam-v1-RotateServiceAccountSecretResponse"></a>

### RotateServiceAccountSecretResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| hydra_client_id | [string](#string) |  |  |
| client_secret | [string](#string) |  | New secret. Returned only in this response |






<a name="paas-iam-v1-SeedIAMPermissionsRequest"></a>

### SeedIAMPermissionsRequest







<a name="paas-iam-v1-SeedIAMPermissionsResponse"></a>

### SeedIAMPermissionsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| admin_role | [Role](#paas-iam-v1-Role) |  | Value returned for operational visibility (corresponds to the standard output of the former CLI flag; renamed from owner to admin in ADR-0028). Since ADR-0031, cmd/project-admin does not need this id as an environment variable (GrantProjectAdminRole resolves it on the server side). |






<a name="paas-iam-v1-SetIdentityProviderEnabledRequest"></a>

### SetIdentityProviderEnabledRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| identity_provider_id | [string](#string) |  |  |
| enabled | [bool](#bool) |  |  |






<a name="paas-iam-v1-SetOperatorNotificationRecipientRequest"></a>

### SetOperatorNotificationRecipientRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_account_id | [string](#string) |  |  |
| receives | [bool](#bool) |  |  |






<a name="paas-iam-v1-SetOperatorNotificationRecipientResponse"></a>

### SetOperatorNotificationRecipientResponse







<a name="paas-iam-v1-TrustedSystemService"></a>

### TrustedSystemService



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_account_id | [string](#string) |  |  |
| granted_by | [string](#string) |  |  |
| grant_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| service_name | [string](#string) |  |  |
| operator_endpoint | [string](#string) |  |  |
| service_group | [string](#string) |  |  |
| receives_operator_notifications | [bool](#bool) |  | If true, OPERATOR-scope notifications are also delivered to this SA (ADR-0126). |






<a name="paas-iam-v1-UpdateIdentityProviderRequest"></a>

### UpdateIdentityProviderRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| identity_provider_id | [string](#string) |  |  |
| resource | [IdentityProvider](#paas-iam-v1-IdentityProvider) |  | New values for the fields listed in update_mask. The changeable fields are display_name, issuer, base_url, client_id, client_secret and scopes. Fields not listed keep their current values. type cannot be changed. |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  |  |






<a name="paas-iam-v1-UserMcpClient"></a>

### UserMcpClient
UserMcpClient is one User&#39;s MCP client.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| user_id | [string](#string) |  |  |
| client_id | [string](#string) |  |  |






<a name="paas-iam-v1-WhoAmIRequest"></a>

### WhoAmIRequest







<a name="paas-iam-v1-WhoAmIResponse"></a>

### WhoAmIResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| user_id | [string](#string) |  |  |
| is_operator | [bool](#bool) |  |  |






<a name="paas-iam-v1-WithdrawAccessRequestRequest"></a>

### WithdrawAccessRequestRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| access_request_id | [string](#string) |  |  |





 


<a name="paas-iam-v1-PermissionTier"></a>

### PermissionTier
PermissionTier classification (ADR-0029): the permission sets of the basic roles are derived
cumulatively, reader&lt;=writer&lt;=admin. The values match paas.serviceoperator.v1.PermissionTier,
but it is redefined in this file to avoid adding a dependency.

| Name | Number | Description |
| ---- | ------ | ----------- |
| PERMISSION_TIER_UNSPECIFIED | 0 |  |
| PERMISSION_TIER_READER | 1 |  |
| PERMISSION_TIER_WRITER | 2 |  |
| PERMISSION_TIER_ADMIN | 3 |  |


 

 


<a name="paas-iam-v1-IamPlatformAdminService"></a>

### IamPlatformAdminService
IamPlatformAdminService turns changes to the permission catalog itself
(RegisterPermission/RegisterPredefinedRole), and bootstrap operations that existed only as CLI
flags of cmd/iam-admin, into RPCs (ADR-0022).
Unlike IamAdminService it has no application-layer authorization through CheckPermission at all.
Reachability is designed to be protected only by the externally unexposed Ingress/routing
boundary, and it must never be put on a public Traefik route (see ADR-0022 Risks).

Under ADR-0023, access requests (creation, withdrawal, cross-project viewing by Operators) and
the Operator management RPCs also live here. These are guarded not by CheckPermission but by the
Operator claim (`is_operator` of the access token; ADR-0049), and require individual
accountability through ForwardAuth (AuthN only) (ADR-0023 Decision 1).

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| RegisterPermission | [RegisterPermissionRequest](#paas-iam-v1-RegisterPermissionRequest) | [RegisterPermissionResponse](#paas-iam-v1-RegisterPermissionResponse) | --- Permission catalog (called by each service at startup / migration) --- Idempotent. bit_index is numbered automatically inside and not returned to the caller (callers deal only with permission_key). tier is used to derive the permission sets of the basic roles (admin/writer/reader) (ADR-0029). |
| RegisterPredefinedRole | [RegisterPredefinedRoleRequest](#paas-iam-v1-RegisterPredefinedRoleRequest) | [Role](#paas-iam-v1-Role) | Registers a predefined role (a per-service set of permissions). Idempotently overwrites one with the same name. |
| InitializeServiceCatalog | [InitializeServiceCatalogRequest](#paas-iam-v1-InitializeServiceCatalogRequest) | [InitializeServiceCatalogResponse](#paas-iam-v1-InitializeServiceCatalogResponse) | An Operator calls ServiceOperatorService.DescribeCatalog of the service named by service_name to obtain its list of permissions and predefined roles, which are then registered as they are with RegisterPermission/RegisterPredefinedRole (ADR-0029). The destination is looked up in trusted_system_services.operator_endpoint. The CLI imports no Go package of other services; it only calls this RPC. |
| SeedIAMPermissions | [SeedIAMPermissionsRequest](#paas-iam-v1-SeedIAMPermissionsRequest) | [SeedIAMPermissionsResponse](#paas-iam-v1-SeedIAMPermissionsResponse) | Registers IAM&#39;s own permission_keys (formerly cmd/iam-admin -seed-iam-permissions). The reflection into the admin/writer/reader basic roles is a side effect of the tier-based recalculation of RegisterPermission (ADR-0029); this RPC does not handle other services&#39; permission_keys at all (each service registers its own through InitializeServiceCatalog). |
| CreateInternalServiceAccount | [CreateInternalServiceAccountRequest](#paas-iam-v1-CreateInternalServiceAccountRequest) | [CreateInternalServiceAccountResponse](#paas-iam-v1-CreateInternalServiceAccountResponse) | Idempotently creates or detects a ServiceAccount with the caller-specified name under the internal Project. It generalizes the &#34;search by name, create if absent&#34; logic with a name argument. |
| ListInternalServiceAccounts | [ListInternalServiceAccountsRequest](#paas-iam-v1-ListInternalServiceAccountsRequest) | [ListInternalServiceAccountsResponse](#paas-iam-v1-ListInternalServiceAccountsResponse) | Lists the ServiceAccounts under the internal Project. Whether one is trusted is determined by comparing with ListTrustedSystemServices (joined by the caller; this RPC itself does not refer to trusted_system_services). |
| ListProjectServiceAccounts | [ListProjectServiceAccountsRequest](#paas-iam-v1-ListProjectServiceAccountsRequest) | [ListProjectServiceAccountsResponse](#paas-iam-v1-ListProjectServiceAccountsResponse) | Lists the ServiceAccounts under any project_id. Unlike ListInternalServiceAccounts (fixed to the internal Project), the caller specifies project_id. This RPC lets Operator Console choose a tenant Project&#39;s ServiceAccount as a notification destination (Notification Service; the same pattern as ADR-0023, &#34;requireOperator alone can read across projects regardless of tenant RoleBindings&#34;, applied to ServiceAccounts too). |
| RotateServiceAccountSecret | [RotateServiceAccountSecretRequest](#paas-iam-v1-RotateServiceAccountSecretRequest) | [RotateServiceAccountSecretResponse](#paas-iam-v1-RotateServiceAccountSecretResponse) | Reissues the Hydra client_secret of the given ServiceAccount (formerly cmd/iam-admin -rotate-project-service-account-secret). It is a generic RPC usable for any ServiceAccount that takes service_account_id, not dedicated to Project Service (renamed in ADR-0042 to the current name without &#34;Project&#34;, ADR-0043). |
| CreateAccessRequest | [CreateAccessRequestRequest](#paas-iam-v1-CreateAccessRequestRequest) | [AccessRequest](#paas-iam-v1-AccessRequest) | Anyone can make a request (design doc 10.5). project_id is not subject to CheckPermission, but approval/rejection is still decided by IamAdminService.ApproveAccessRequest / RejectAccessRequest with the target Project&#39;s permissions. |
| WithdrawAccessRequest | [WithdrawAccessRequestRequest](#paas-iam-v1-WithdrawAccessRequestRequest) | [AccessRequest](#paas-iam-v1-AccessRequest) | Only the requester can withdraw their own request while it is still pending. |
| ListAccessRequests | [ListPlatformAccessRequestsRequest](#paas-iam-v1-ListPlatformAccessRequestsRequest) | [ListAccessRequestsResponse](#paas-iam-v1-ListAccessRequestsResponse) | Takes no project_id: returns all requests by requesters registered in platform_operators, across projects, as a queue shared by all Operators (different from the project_id-scoped version, IamAdminService.ListAccessRequests). |
| CheckRevokedMcpClients | [CheckRevokedMcpClientsRequest](#paas-iam-v1-CheckRevokedMcpClientsRequest) | [CheckRevokedMcpClientsResponse](#paas-iam-v1-CheckRevokedMcpClientsResponse) | Returns only information about the caller (the same &#34;no arguments&#34; pattern as GetCurrentUser). Used for the login gate and UI display control of Operator Console. Returns which of the given clients their User removed (ADR-0169), so that Project Service closes the Tasks they created. Trusted system service only. |
| WhoAmI | [WhoAmIRequest](#paas-iam-v1-WhoAmIRequest) | [WhoAmIResponse](#paas-iam-v1-WhoAmIResponse) |  |
| GrantOperator | [GrantOperatorRequest](#paas-iam-v1-GrantOperatorRequest) | [GrantOperatorResponse](#paas-iam-v1-GrantOperatorResponse) | Only an existing Operator can appoint another as an Operator. |
| RevokeOperator | [RevokeOperatorRequest](#paas-iam-v1-RevokeOperatorRequest) | [RevokeOperatorResponse](#paas-iam-v1-RevokeOperatorResponse) | Refused if it would leave zero registered Operators. |
| ListOperators | [ListOperatorsRequest](#paas-iam-v1-ListOperatorsRequest) | [ListOperatorsResponse](#paas-iam-v1-ListOperatorsResponse) |  |
| ListAllUsers | [ListAllUsersRequest](#paas-iam-v1-ListAllUsersRequest) | [ListUsersResponse](#paas-iam-v1-ListUsersResponse) | Returns the id/email of all Users (regardless of organization). Dedicated to Operator Console, for example to search for the target of GrantOperator, and guarded by requireOperator. The tenant-facing IamAdminService.ListUsers returns only members of the caller&#39;s organization. |
| DeactivateUser | [DeactivateUserRequest](#paas-iam-v1-DeactivateUserRequest) | [DeactivateUserResponse](#paas-iam-v1-DeactivateUserResponse) | Deactivates a user (ADR-0139). A deactivated user cannot obtain new tokens (login, refresh, device) and is denied by every IAM Authz check. Hydra consent/login sessions (including refresh tokens) are also revoked. Already issued access tokens can still pass, until their lifetime (10 minutes) ends, on paths that do not go through IAM Authz. You cannot deactivate yourself. Idempotent. |
| ReactivateUser | [ReactivateUserRequest](#paas-iam-v1-ReactivateUserRequest) | [ReactivateUserResponse](#paas-iam-v1-ReactivateUserResponse) | Reactivates a deactivated user (ADR-0139). Revoked sessions are not restored, and the user must log in again. Idempotent. |
| RemovePrincipalFromOrganization | [RemovePrincipalFromOrganizationRequest](#paas-iam-v1-RemovePrincipalFromOrganizationRequest) | [RemovePrincipalFromOrganizationResponse](#paas-iam-v1-RemovePrincipalFromOrganizationResponse) | Removes the access of a user who was removed from an Organization from all Projects under that Organization (ADR-0139). The ids of its Projects are obtained from Project Service, and in each Project the user&#39;s RoleBindings and group memberships are deleted. Idempotent; if it fails partway, rerunning converges. The only caller is Organization Service (trusted system service). |
| CheckUser | [CheckUserRequest](#paas-iam-v1-CheckUserRequest) | [CheckUserResponse](#paas-iam-v1-CheckUserResponse) | Returns whether principal_id belongs to an IAM user (User). Organization Service checks it before adding an owner (a ServiceAccount cannot be an owner). The only caller is Organization Service (trusted system service). |
| GetAppliedProjectServices | [GetAppliedProjectServicesRequest](#paas-iam-v1-GetAppliedProjectServicesRequest) | [GetAppliedProjectServicesResponse](#paas-iam-v1-GetAppliedProjectServicesResponse) | Returns the version of service enablement that IAM has applied to the Project (ADR-0100). Project Service uses it to determine whether the enablement has reached authorization (IN_PROGRESS or AVAILABLE). The only caller is Project Service (trusted system service). |
| RegisterTrustedSystemService | [RegisterTrustedSystemServiceRequest](#paas-iam-v1-RegisterTrustedSystemServiceRequest) | [RegisterTrustedSystemServiceResponse](#paas-iam-v1-RegisterTrustedSystemServiceResponse) | An existing Operator registers the ServiceAccount of an internal system as trusted. granted_by/granted_at are always fixed to the caller and the server time, and are not accepted in request fields (the same policy as CreateAccessRequest and others: &#34;identify the caller from the ForwardAuth header and do not trust request fields&#34;). |
| RevokeTrustedSystemService | [RevokeTrustedSystemServiceRequest](#paas-iam-v1-RevokeTrustedSystemServiceRequest) | [RevokeTrustedSystemServiceResponse](#paas-iam-v1-RevokeTrustedSystemServiceResponse) | Idempotent. A call for a service_account_id that is not registered also succeeds as a no-op (unlike PlatformOperatorService.Revoke, there is no &#34;last one&#34; floor). |
| JoinServiceGroup | [JoinServiceGroupRequest](#paas-iam-v1-JoinServiceGroupRequest) | [JoinServiceGroupResponse](#paas-iam-v1-JoinServiceGroupResponse) | Makes an ordinary ServiceAccount a member of a service&#39;s group (&lt;service&gt;-controllers, internal Project) (ADR-0151). It is not registered as a trusted system service. It gets only the permissions of the RoleBindings attached to the group (for example, a workload cluster&#39;s cache pulls from Projects that have Registry enabled). The group is created if absent. Idempotent. Operator only. |
| LeaveServiceGroup | [LeaveServiceGroupRequest](#paas-iam-v1-LeaveServiceGroupRequest) | [LeaveServiceGroupResponse](#paas-iam-v1-LeaveServiceGroupResponse) | Idempotent. A service_account_id that is not a member also succeeds. |
| ListTrustedSystemServices | [ListTrustedSystemServicesRequest](#paas-iam-v1-ListTrustedSystemServicesRequest) | [ListTrustedSystemServicesResponse](#paas-iam-v1-ListTrustedSystemServicesResponse) |  |
| SetOperatorNotificationRecipient | [SetOperatorNotificationRecipientRequest](#paas-iam-v1-SetOperatorNotificationRecipientRequest) | [SetOperatorNotificationRecipientResponse](#paas-iam-v1-SetOperatorNotificationRecipientResponse) | Sets whether a trusted system service receives OPERATOR-scope notifications (ADR-0126). It is not put in the ledger of individual Operators (platform_operators) but held as a flag in the registry. Dedicated to human Operators (same as RegisterTrustedSystemService), so that an automation SA cannot make itself a recipient. An unregistered service_account_id is NOT_FOUND. Idempotent. |
| GetTrustedSystemServiceByName | [GetTrustedSystemServiceByNameRequest](#paas-iam-v1-GetTrustedSystemServiceByNameRequest) | [TrustedSystemService](#paas-iam-v1-TrustedSystemService) | Resolves operator_endpoint from service_name (a lookup in the &#34;service name -&gt; destination&#34; registry of ADR-0029/0030). Used both by the internal implementation of InitializeServiceCatalog and by EnableService of Project Service. It can be called with either requireOperator or requireTrustedSystemService (because trusted services themselves need to look up the destination of other services). |
| ListRegisteredServices | [ListRegisteredServicesRequest](#paas-iam-v1-ListRegisteredServicesRequest) | [ListRegisteredServicesResponse](#paas-iam-v1-ListRegisteredServicesResponse) | Returns registered services with their lifecycle declarations (enablement / depends_on / handles_project_deletion; ADR-0075). Project Service uses it for dependency checks on enabling/disabling and to derive the order of the deletion cascade. It can be called with either requireOperator or requireTrustedSystemService. Rows with no service_name set are not included. The registry is small, so there is no paging. |
| GrantProjectAdminRole | [GrantProjectAdminRoleRequest](#paas-iam-v1-GrantProjectAdminRoleRequest) | [RoleBinding](#paas-iam-v1-RoleBinding) | Dedicated to Project Service (ADR-0031): grants IAM&#39;s &#34;admin&#34; basic role to the principal who created project_id. Unlike CreateTrustedRoleBinding, it does not take role_id from the caller but resolves it on the server with catalog.GetRoleByName(&#34;admin&#34;) (it always exists uniquely through the migration seed of ADR-0028). The caller (cmd/project-admin) does not need to know the id of the admin role at all, and environment variables such as PROJECT_ADMIN_ADMIN_ROLE_ID become unnecessary. The guard is the same requireTrustedSystemService as CreateTrustedRoleBinding. |
| GrantRoleToServiceGroup | [GrantRoleToServiceGroupRequest](#paas-iam-v1-GrantRoleToServiceGroupRequest) | [RoleBinding](#paas-iam-v1-RoleBinding) | A trusted system service grants a predefined role in the target project to its own &#34;service group&#34; (ADR-0098). The grantee is not a request field but is fixed to the group of the service that the authenticated calling SA belongs to (RegisterTrustedSystemService.service_group) (the self-declaration principle of ADR-0030). role_name is limited to predefined roles included in the grantable_roles that the calling service declared in DescribeCatalog. The guard is the same requireTrustedSystemService as GrantProjectAdminRole. The caller treats AlreadyExists as success. An unregistered role is FailedPrecondition. |
| GrantRoleToProjectAgent | [GrantRoleToProjectAgentRequest](#paas-iam-v1-GrantRoleToProjectAgentRequest) | [RoleBinding](#paas-iam-v1-RoleBinding) | A trusted system service grants a predefined role from its own declared grantable_roles to the Project agent of the target Project (project-agent:&lt;project_id&gt;, ADR-0132). The grantee and the target Project are derived from the same project_id, so it cannot be used to grant to another Project. The check of role_name is the same as GrantRoleToServiceGroup (limited to predefined roles declared by the calling service). The caller treats AlreadyExists as success. An unregistered role is FailedPrecondition. |
| ResolveProjectAgent | [ResolveProjectAgentRequest](#paas-iam-v1-ResolveProjectAgentRequest) | [ResolveProjectAgentResponse](#paas-iam-v1-ResolveProjectAgentResponse) | A trusted system service (registry-admin) passes the Pod ServiceAccount token (pull-only audience) presented on a kubelet pull, and IAM verifies it, derives the Project agent (project-agent:&lt;project_id&gt;, ADR-0132) and returns it. The principal has no credentials and does not exist outside this response. Token verification, the Namespace-&gt;Project lookup and the cluster match check are all done inside IAM. Failures are Unauthenticated (caused by the caller); upstream failures are Unavailable. |
| CheckClusterTokenTrust | [CheckClusterTokenTrustRequest](#paas-iam-v1-CheckClusterTokenTrustRequest) | [CheckClusterTokenTrustResponse](#paas-iam-v1-CheckClusterTokenTrustResponse) | Checks whether IAM accepts the signature and issuer of a ServiceAccount token issued by a workload cluster (cluster acceptance check, ADR-0147). Only tokens with the check-only audience (pkg/clustertrust.Audience) are accepted, so a token sent here cannot be used for exchange or image pull. It creates and issues nothing. The caller is an operator, so a rejection returns the reason as FailedPrecondition. |
| CreateIdentityProvider | [CreateIdentityProviderRequest](#paas-iam-v1-CreateIdentityProviderRequest) | [IdentityProvider](#paas-iam-v1-IdentityProvider) | Registers an IdP with source=api. client_secret is stored with envelope encryption on the server side. |
| UpdateIdentityProvider | [UpdateIdentityProviderRequest](#paas-iam-v1-UpdateIdentityProviderRequest) | [IdentityProvider](#paas-iam-v1-IdentityProvider) | Updates an IdP with source=api (type cannot be changed). If client_secret is empty, the existing secret is kept. Rows with source=config cannot be edited (FailedPrecondition). |
| SetIdentityProviderEnabled | [SetIdentityProviderEnabledRequest](#paas-iam-v1-SetIdentityProviderEnabledRequest) | [IdentityProvider](#paas-iam-v1-IdentityProvider) | Enables / disables. Rows with source=config are allowed too. Disabling the last enabled IdP is FailedPrecondition. |
| DeleteIdentityProvider | [DeleteIdentityProviderRequest](#paas-iam-v1-DeleteIdentityProviderRequest) | [DeleteIdentityProviderResponse](#paas-iam-v1-DeleteIdentityProviderResponse) | Rows with source=config cannot be deleted. Deleting the last enabled IdP is FailedPrecondition. |
| ListIdentityProviders | [ListIdentityProvidersRequest](#paas-iam-v1-ListIdentityProvidersRequest) | [ListIdentityProvidersResponse](#paas-iam-v1-ListIdentityProvidersResponse) |  |

 



<a name="paas_manifest_v1_manifest_platform-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/manifest/v1/manifest_platform.proto



<a name="paas-manifest-v1-AddCommonTemplateVersionRequest"></a>

### AddCommonTemplateVersionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| template_id | [string](#string) |  |  |
| parameters | [TemplateParameter](#paas-manifest-v1-TemplateParameter) | repeated |  |
| manifest | [string](#string) |  |  |






<a name="paas-manifest-v1-CreateCommonTemplateRequest"></a>

### CreateCommonTemplateRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| description | [string](#string) |  |  |
| parameters | [TemplateParameter](#paas-manifest-v1-TemplateParameter) | repeated |  |
| manifest | [string](#string) |  |  |






<a name="paas-manifest-v1-DeleteCommonTemplateRequest"></a>

### DeleteCommonTemplateRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| template_id | [string](#string) |  |  |






<a name="paas-manifest-v1-DeleteCommonTemplateResponse"></a>

### DeleteCommonTemplateResponse







<a name="paas-manifest-v1-GetCommonTemplateRequest"></a>

### GetCommonTemplateRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| template_id | [string](#string) |  |  |
| version | [int32](#int32) |  | 0 is the latest. |






<a name="paas-manifest-v1-ListCommonTemplatesRequest"></a>

### ListCommonTemplatesRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-manifest-v1-ListCommonTemplatesResponse"></a>

### ListCommonTemplatesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| templates | [Template](#paas-manifest-v1-Template) | repeated |  |
| next_page_token | [string](#string) |  |  |





 

 

 


<a name="paas-manifest-v1-ManifestPlatformAdminService"></a>

### ManifestPlatformAdminService
ADR-0179 decision 5. Common templates: registered by operators and usable in all Projects.
Exposed only on the internal entryPoint and limited to Platform Operators
(ADR-0022/0023). The tenant ManifestService only reads common templates.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateCommonTemplate | [CreateCommonTemplateRequest](#paas-manifest-v1-CreateCommonTemplateRequest) | [Template](#paas-manifest-v1-Template) |  |
| AddCommonTemplateVersion | [AddCommonTemplateVersionRequest](#paas-manifest-v1-AddCommonTemplateVersionRequest) | [TemplateVersion](#paas-manifest-v1-TemplateVersion) |  |
| ListCommonTemplates | [ListCommonTemplatesRequest](#paas-manifest-v1-ListCommonTemplatesRequest) | [ListCommonTemplatesResponse](#paas-manifest-v1-ListCommonTemplatesResponse) |  |
| GetCommonTemplate | [GetCommonTemplateRequest](#paas-manifest-v1-GetCommonTemplateRequest) | [GetTemplateResponse](#paas-manifest-v1-GetTemplateResponse) |  |
| DeleteCommonTemplate | [DeleteCommonTemplateRequest](#paas-manifest-v1-DeleteCommonTemplateRequest) | [DeleteCommonTemplateResponse](#paas-manifest-v1-DeleteCommonTemplateResponse) |  |

 



<a name="paas_metering_v1_metering_platform_admin-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/metering/v1/metering_platform_admin.proto



<a name="paas-metering-v1-CollectorSourceStatus"></a>

### CollectorSourceStatus



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| source | [string](#string) |  | Unit of collection. The source name, &#34;&lt;source&gt;/cluster:&lt;id&gt;&#34; per cluster, or &#34;rollup:daily&#34; for the daily rollup. |
| last_ok_period_start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Start of the last period that became ok. Unset if there is no ok in the last 7 days. |
| lag_seconds | [int64](#int64) | optional | Current time minus the end of the last period that became ok. Unset if there is no ok. |
| failed_period_start_times | [google.protobuf.Timestamp](#google-protobuf-Timestamp) | repeated | Starts of the periods currently failed (oldest first, up to 100). |
| last_error | [string](#string) |  | Error of the most recent failed period. |
| gap_periods | [int32](#int32) |  | Number of periods closed as missing (gap) because they fell out of the window. |






<a name="paas-metering-v1-ExportUsageRequest"></a>

### ExportUsageRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Period [start, end). Rounded down / up to UTC days for DAY and UTC hours for HOUR. The maximum is 732 days for DAY and 31 days for HOUR. |
| end_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| granularity | [Granularity](#paas-metering-v1-Granularity) |  | GRANULARITY_HOUR or GRANULARITY_DAY. |
| organization_id | [string](#string) |  | Optional filters. |
| project_id | [string](#string) |  |  |
| reason | [string](#string) |  | Required (cannot be only whitespace). It is kept in the audit log. |






<a name="paas-metering-v1-ExportUsageResponse"></a>

### ExportUsageResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| records | [UsageRecord](#paas-metering-v1-UsageRecord) | repeated | Chunk of rows in primary key order. |






<a name="paas-metering-v1-GetCollectorStatusRequest"></a>

### GetCollectorStatusRequest







<a name="paas-metering-v1-GetCollectorStatusResponse"></a>

### GetCollectorStatusResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| sources | [CollectorSourceStatus](#paas-metering-v1-CollectorSourceStatus) | repeated | Ascending by source. |






<a name="paas-metering-v1-GetOrganizationUsageRequest"></a>

### GetOrganizationUsageRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| organization_id | [string](#string) |  |  |
| start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Period [start, end). Rounded down / up to UTC day boundaries. Maximum 400 days. |
| end_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| meters | [string](#string) | repeated | Target meters. All meters if empty. |






<a name="paas-metering-v1-GetOrganizationUsageResponse"></a>

### GetOrganizationUsageResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| totals | [MeterTotal](#paas-metering-v1-MeterTotal) | repeated | Per-meter totals for the whole Organization. |
| projects | [ProjectUsage](#paas-metering-v1-ProjectUsage) | repeated | Breakdown per Project. Ascending by project_id. |






<a name="paas-metering-v1-ListUsageAcrossProjectsRequest"></a>

### ListUsageAcrossProjectsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| meter | [string](#string) |  | Required. A meter name that appears in ListMeters. |
| start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| end_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-metering-v1-ListUsageAcrossProjectsResponse"></a>

### ListUsageAcrossProjectsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| unit | [string](#string) |  | Unit of meter. |
| projects | [ProjectMeterUsage](#paas-metering-v1-ProjectMeterUsage) | repeated | Descending by quantity (Projects without quantity come last), then ascending by project_id. |
| next_page_token | [string](#string) |  |  |






<a name="paas-metering-v1-MeterTotal"></a>

### MeterTotal
MeterTotal is the total of one meter within the period (services and clusters are summed).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| meter | [string](#string) |  |  |
| unit | [string](#string) |  |  |
| quantity | [string](#string) | optional | Decimal string. The sum of complete days; unset when there is no complete part (distinct from 0). |
| incomplete_hours | [int32](#int32) |  | Total duration of missing data. If not 0, quantity is lower than the actual value. |






<a name="paas-metering-v1-ProjectMeterUsage"></a>

### ProjectMeterUsage



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| organization_id | [string](#string) |  |  |
| quantity | [string](#string) | optional |  |
| incomplete_hours | [int32](#int32) |  |  |






<a name="paas-metering-v1-ProjectUsage"></a>

### ProjectUsage



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| meters | [MeterTotal](#paas-metering-v1-MeterTotal) | repeated |  |






<a name="paas-metering-v1-UsageRecord"></a>

### UsageRecord



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| cluster_id | [string](#string) |  |  |
| service | [string](#string) |  |  |
| meter | [string](#string) |  |  |
| period_start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Start of the period (UTC). |
| organization_id | [string](#string) |  |  |
| quantity | [string](#string) | optional | Unset for rows of missing data. |
| unit | [string](#string) |  |  |
| complete | [bool](#bool) |  |  |
| incomplete_hours | [int32](#int32) |  | Meaningful only for DAY. Number of hours of missing data. |





 

 

 


<a name="paas-metering-v1-MeteringPlatformAdminService"></a>

### MeteringPlatformAdminService
ADR-0123, metering-service-design.md 6.2. Usage queries for Operators and trusted system
services. Served only on the internal entryPoint and protected only by the is_operator claim
(ADR-0023: CheckPermission is not used, and trusted services are not let through either). It is a
service separate from the tenant-facing MeteringService so that only Operators can reach it.
Aggregates are built from rolled-up days (usage_daily). Day boundaries are UTC.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| GetOrganizationUsage | [GetOrganizationUsageRequest](#paas-metering-v1-GetOrganizationUsageRequest) | [GetOrganizationUsageResponse](#paas-metering-v1-GetOrganizationUsageResponse) | GetOrganizationUsage returns the total per Organization with a breakdown per Project. |
| ListUsageAcrossProjects | [ListUsageAcrossProjectsRequest](#paas-metering-v1-ListUsageAcrossProjectsRequest) | [ListUsageAcrossProjectsResponse](#paas-metering-v1-ListUsageAcrossProjectsResponse) | ListUsageAcrossProjects orders all Projects by usage, largest first, for one meter. |
| ExportUsage | [ExportUsageRequest](#paas-metering-v1-ExportUsageRequest) | [ExportUsageResponse](#paas-metering-v1-ExportUsageResponse) stream | ExportUsage writes out the usage rows of a period as they are (server stream). Because it reads rows of all tenants, reason is required, and it is recorded in the audit log as metering.usage.export. |
| GetCollectorStatus | [GetCollectorStatusRequest](#paas-metering-v1-GetCollectorStatusRequest) | [GetCollectorStatusResponse](#paas-metering-v1-GetCollectorStatusResponse) | GetCollectorStatus returns, per source, success or failure of collection over the last 7 days, the periods with missing data and the lag. |

 



<a name="paas_notification_v1_notification_platform-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/notification/v1/notification_platform.proto



<a name="paas-notification-v1-SendNotificationRequest"></a>

### SendNotificationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| scope | [Scope](#paas-notification-v1-Scope) |  |  |
| project_id | [string](#string) |  | Required for scope=PROJECT, ignored otherwise. |
| principal_id | [string](#string) |  | Required for scope=PRINCIPAL, ignored otherwise. |
| message | [string](#string) |  | Becomes the resulting Notification&#39;s event_type verbatim - the same &#34;free display string&#34; every other source service&#39;s event_type already is (notification.proto&#39;s own doc comment), so it is capped at the same 128 bytes and rendered by the bell exactly like any other event, with no special-casing. |
| severity | [Severity](#paas-notification-v1-Severity) |  | SEVERITY_UNSPECIFIED is rejected the same as every other source service&#39;s event - the Operator composing this notification must pick one explicitly (notification.proto&#39;s Severity doc comment). |






<a name="paas-notification-v1-SendNotificationResponse"></a>

### SendNotificationResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| notification_id | [string](#string) |  |  |





 

 

 


<a name="paas-notification-v1-NotificationPlatformAdminService"></a>

### NotificationPlatformAdminService
notification-service-design.md chapter 2. Notification queries for Operators and trusted system
services (the same pattern as AuditPlatformAdminService). Exposed by cmd/notification-admin, but
only on an internal route that is not reachable externally (ForwardAuth with AuthN only). The
guard is the is_operator claim of the access token (ADR-0049); CheckPermission is not used.

It reuses the same message types as NotificationService (design doc chapter 7). The recipient is
the calling Operator (the principal of the Traefik ForwardAuth headers), and queries cannot be
made on behalf of another Operator.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListNotifications | [ListNotificationsRequest](#paas-notification-v1-ListNotificationsRequest) | [ListNotificationsResponse](#paas-notification-v1-ListNotificationsResponse) |  |
| WatchNotifications | [WatchNotificationsRequest](#paas-notification-v1-WatchNotificationsRequest) | [Notification](#paas-notification-v1-Notification) stream | WatchNotifications is a server stream and is therefore not an MCP tool (MCP tools are unary); it is reachable from the SDK and minerva-operator only. It ends when the token expires, like NotificationService&#39;s. |
| MarkAsRead | [MarkAsReadRequest](#paas-notification-v1-MarkAsReadRequest) | [MarkAsReadResponse](#paas-notification-v1-MarkAsReadResponse) |  |
| SendNotification | [SendNotificationRequest](#paas-notification-v1-SendNotificationRequest) | [SendNotificationResponse](#paas-notification-v1-SendNotificationResponse) | SendNotification lets an Operator author and send a notification directly (unlike the three RPCs above, which only ever read the caller&#39;s own). It is not ingest: the request goes to notification-worker exactly the same way any other source service&#39;s event does (pkg/platformevents, ADR-0053) - this RPC only builds that event from the Operator&#39;s input and confirms it was accepted. |
| CreateDestination | [CreateDestinationRequest](#paas-notification-v1-CreateDestinationRequest) | [CreateDestinationResponse](#paas-notification-v1-CreateDestinationResponse) |  |
| ListDestinations | [ListDestinationsRequest](#paas-notification-v1-ListDestinationsRequest) | [ListDestinationsResponse](#paas-notification-v1-ListDestinationsResponse) |  |
| GetDestination | [GetDestinationRequest](#paas-notification-v1-GetDestinationRequest) | [GetDestinationResponse](#paas-notification-v1-GetDestinationResponse) |  |
| UpdateDestination | [UpdateDestinationRequest](#paas-notification-v1-UpdateDestinationRequest) | [UpdateDestinationResponse](#paas-notification-v1-UpdateDestinationResponse) | resource.etag is required: INVALID_ARGUMENT if missing, ABORTED if stale. |
| DeleteDestination | [DeleteDestinationRequest](#paas-notification-v1-DeleteDestinationRequest) | [DeleteDestinationResponse](#paas-notification-v1-DeleteDestinationResponse) |  |
| TestDestination | [TestDestinationRequest](#paas-notification-v1-TestDestinationRequest) | [TestDestinationResponse](#paas-notification-v1-TestDestinationResponse) |  |

 



<a name="paas_organization_v1_organization_platform-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/organization/v1/organization_platform.proto



<a name="paas-organization-v1-CheckMembershipRequest"></a>

### CheckMembershipRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| organization_id | [string](#string) |  |  |
| principal_id | [string](#string) |  |  |






<a name="paas-organization-v1-CheckMembershipResponse"></a>

### CheckMembershipResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| is_member | [bool](#bool) |  |  |
| role | [string](#string) |  | The role (&#34;owner&#34; or &#34;member&#34;) in organization_members when is_member is true. Empty for non-members. Used by AI service and others to decide operations allowed only to owners. |






<a name="paas-organization-v1-EnsurePlatformOrganizationMembershipRequest"></a>

### EnsurePlatformOrganizationMembershipRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| principal_id | [string](#string) |  |  |






<a name="paas-organization-v1-EnsurePlatformOrganizationMembershipResponse"></a>

### EnsurePlatformOrganizationMembershipResponse







<a name="paas-organization-v1-ListMemberPrincipalIDsRequest"></a>

### ListMemberPrincipalIDsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| organization_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-organization-v1-ListMemberPrincipalIDsResponse"></a>

### ListMemberPrincipalIDsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| principal_ids | [string](#string) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-organization-v1-ListOrganizationIDsForPrincipalRequest"></a>

### ListOrganizationIDsForPrincipalRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| principal_id | [string](#string) |  |  |






<a name="paas-organization-v1-ListOrganizationIDsForPrincipalResponse"></a>

### ListOrganizationIDsForPrincipalResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| organization_ids | [string](#string) | repeated |  |





 

 

 


<a name="paas-organization-v1-OrganizationPlatformAdminService"></a>

### OrganizationPlatformAdminService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CheckMembership | [CheckMembershipRequest](#paas-organization-v1-CheckMembershipRequest) | [CheckMembershipResponse](#paas-organization-v1-CheckMembershipResponse) | Called by Project Service in CreateProject to check whether the calling principal is a member of the given Organization. |
| ListOrganizationIDsForPrincipal | [ListOrganizationIDsForPrincipalRequest](#paas-organization-v1-ListOrganizationIDsForPrincipalRequest) | [ListOrganizationIDsForPrincipalResponse](#paas-organization-v1-ListOrganizationIDsForPrincipalResponse) | Called by Project Service in ListProjects to get the list of Organization IDs the calling principal belongs to. |
| ListMemberPrincipalIDs | [ListMemberPrincipalIDsRequest](#paas-organization-v1-ListMemberPrincipalIDsRequest) | [ListMemberPrincipalIDsResponse](#paas-organization-v1-ListMemberPrincipalIDsResponse) | Called by IAM Admin in ListUsers(organization_id) to get, page by page, the principal_ids of the members of the given Organization. IAM returns only these as Users and never returns a User outside the organization (user information stays unified on the IAM side, and Organization Service answers only &#34;which Users are members of the organization&#34;). |
| EnsurePlatformOrganizationMembership | [EnsurePlatformOrganizationMembershipRequest](#paas-organization-v1-EnsurePlatformOrganizationMembershipRequest) | [EnsurePlatformOrganizationMembershipResponse](#paas-organization-v1-EnsurePlatformOrganizationMembershipResponse) | Called by IAM Admin when the bootstrap Operator (IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL) logs in (resolves the second 2026-09-25 addendum of ADR-0058; the same &#34;idempotent operation that may be called on every login&#34; pattern as hydralogin.CallbackHandler.ProjectAdmins/Operators). Adds principal_id as an owner of the &#34;platform Organization&#34; with a fixed ID (reserved UUID 00000000-0000-0000-0000-000000000001, seeded in the Organization Service DB by db/organization/migrations 000003). organization_id is not taken from the caller, for the same lesson as the CreateRoleBinding family (ADR-0031): instead of a general RPC that &#34;can add any principal as an owner of any Organization&#34;, it is narrowed to this single bootstrap use. |

 



<a name="paas_project_v1_project_platform-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/project/v1/project_platform.proto



<a name="paas-project-v1-CheckTaskOpenRequest"></a>

### CheckTaskOpenRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| task_id | [string](#string) |  |  |






<a name="paas-project-v1-CheckTaskOpenResponse"></a>

### CheckTaskOpenResponse







<a name="paas-project-v1-ClusterInfo"></a>

### ClusterInfo
ClusterInfo is one registered workload cluster (ADR-0097).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| cluster_id | [string](#string) |  |  |
| api_server_url | [string](#string) |  |  |
| oidc_issuer | [string](#string) |  |  |
| jwks_url | [string](#string) |  |  |
| state | [string](#string) |  | state is &#34;STANDBY&#34;, &#34;ACTIVE&#34; or &#34;DRAINING&#34; (ADR-0146). |
| capacity_units | [int32](#int32) |  | capacity_units: the reservation line (ADR-0146). A reservation that would make the total of the Projects&#39; reservations exceed it is rejected (an Application is 1 unit). |
| reserved_units | [int32](#int32) |  | reserved_units: total number of units that live Projects (other than DELETED) reserve on this cluster. The difference from capacity_units is the room for existing Projects to grow, and the difference from placement_units is what remains for accepting new Projects. |
| arch | [string](#string) |  | arch: CPU architecture of the cluster&#39;s nodes. &#34;amd64&#34; or &#34;arm64&#34; (ADR-0144). |
| placement_units | [int32](#int32) |  | placement_units: the placement line (ADR-0146). Once reserved_units reaches it, no new Project is placed. Reservations of existing Projects pass up to capacity_units. |
| reserved_functions | [int32](#int32) |  | reserved_functions: the part of reserved_units that is Functions. |
| function_placement | [int32](#int32) |  | function_placement / function_capacity: the placement line and reservation line for the number of Functions only. No new Project is placed on a cluster where either dimension has reached its placement line. |
| function_capacity | [int32](#int32) |  |  |
| verified | [bool](#bool) |  | verified: whether a passed acceptance check is valid. The condition for being able to become ACTIVE. |
| verify_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | verify_time: time the last pass was recorded. The time remains even for a pass that became invalid. Unset if there is no record. |
| connection_fingerprint | [string](#string) |  | connection_fingerprint: digest of the current connection items. Read it before the check and attach it to the record of the pass (RecordClusterVerification). |






<a name="paas-project-v1-EnableCoreServicesForInternalProjectRequest"></a>

### EnableCoreServicesForInternalProjectRequest







<a name="paas-project-v1-EnableCoreServicesForInternalProjectResponse"></a>

### EnableCoreServicesForInternalProjectResponse







<a name="paas-project-v1-FindMissingResourcesRequest"></a>

### FindMissingResourcesRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_ids | [string](#string) | repeated |  |
| environment_ids | [string](#string) | repeated |  |






<a name="paas-project-v1-FindMissingResourcesResponse"></a>

### FindMissingResourcesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| missing_project_ids | [string](#string) | repeated | IDs of the Projects in the input that do not exist or have been deleted (in input order, without duplicates). |
| missing_environment_ids | [string](#string) | repeated | IDs of the Environments in the input that do not exist (in input order, without duplicates). |






<a name="paas-project-v1-FiringAlert"></a>

### FiringAlert
FiringAlert is one alert Alertmanager reports as active.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| severity | [string](#string) |  | The alert&#39;s severity label (&#34;critical&#34;, &#34;warning&#34;, ...); empty when it has none. |
| summary | [string](#string) |  | The summary annotation; empty when it has none. |
| start_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-project-v1-GetEnvironmentPlacementRequest"></a>

### GetEnvironmentPlacementRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| environment_id | [string](#string) |  |  |






<a name="paas-project-v1-GetEnvironmentPlacementResponse"></a>

### GetEnvironmentPlacementResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| cluster_id | [string](#string) |  |  |






<a name="paas-project-v1-GetProjectDeletionRequest"></a>

### GetProjectDeletionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-project-v1-GetProjectDeletionResponse"></a>

### GetProjectDeletionResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| state | [ProjectState](#paas-project-v1-ProjectState) |  | state: one of DELETE_REQUESTED / DELETING / DELETED. |
| delete_request_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| grace_period_expire_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Time the grace period expires (delete_request_time &#43; grace period). Meaningful only for DELETE_REQUESTED, but always returned for reference after it has passed. |
| tasks | [ProjectDeletionTask](#paas-project-v1-ProjectDeletionTask) | repeated |  |
| edges | [ProjectDeletionEdge](#paas-project-v1-ProjectDeletionEdge) | repeated |  |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | DELETING/AwaitingOperator when a task FAILED (ADR-0136); the failed tasks carry the cause. |






<a name="paas-project-v1-GetProjectOrganizationsRequest"></a>

### GetProjectOrganizationsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_ids | [string](#string) | repeated |  |






<a name="paas-project-v1-GetProjectOrganizationsResponse"></a>

### GetProjectOrganizationsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| organization_ids | [GetProjectOrganizationsResponse.OrganizationIdsEntry](#paas-project-v1-GetProjectOrganizationsResponse-OrganizationIdsEntry) | repeated | project_id -&gt; organization_id. Includes only Projects whose membership is known. |






<a name="paas-project-v1-GetProjectOrganizationsResponse-OrganizationIdsEntry"></a>

### GetProjectOrganizationsResponse.OrganizationIdsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="paas-project-v1-GetProjectStateRequest"></a>

### GetProjectStateRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-project-v1-GetProjectStateResponse"></a>

### GetProjectStateResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| deleted | [bool](#bool) |  | true if and only if the Project&#39;s state is the final DELETED (tombstone). false for DELETE_REQUESTED/DELETING, because cleanup has not completed. |
| cluster_id | [string](#string) |  | ID of the workload cluster the Project is placed on (ADR-0097; it does not change after creation). registry-admin looks it up to determine the scope of per-cluster kubelet pull credentials (ADR-0073 section 8). Empty for a nonexistent Project (as with deleted=false, existence must not be distinguishable). |
| delete_requested | [bool](#bool) |  | true only when the Project is DELETE_REQUESTED (scheduled for deletion; it can be restored). Application Service uses it to decide whether the link of a GitHub installation can be moved to another Project (ADR-0121 Decision 3). false for a nonexistent Project. |
| deleting | [bool](#bool) |  | true only when the Project is DELETING (cleanup running). IAM does not restrict permissions on DELETING, so services that could leave data behind after cleanup (publishing of manifest templates) refer to it. |






<a name="paas-project-v1-ListClustersRequest"></a>

### ListClustersRequest







<a name="paas-project-v1-ListClustersResponse"></a>

### ListClustersResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| clusters | [ClusterInfo](#paas-project-v1-ClusterInfo) | repeated |  |






<a name="paas-project-v1-ListFiringAlertsRequest"></a>

### ListFiringAlertsRequest







<a name="paas-project-v1-ListFiringAlertsResponse"></a>

### ListFiringAlertsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| alerts | [FiringAlert](#paas-project-v1-FiringAlert) | repeated |  |






<a name="paas-project-v1-ListProjectDeletionsRequest"></a>

### ListProjectDeletionsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| state_filter | [ProjectState](#paas-project-v1-ProjectState) | repeated | If empty, all of DELETE_REQUESTED / DELETING / DELETED. ACTIVE and UNSPECIFIED are INVALID_ARGUMENT. |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-project-v1-ListProjectDeletionsResponse"></a>

### ListProjectDeletionsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| deletions | [ProjectDeletionSummary](#paas-project-v1-ProjectDeletionSummary) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-project-v1-ListProjectIdsByOrganizationRequest"></a>

### ListProjectIdsByOrganizationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| organization_id | [string](#string) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-project-v1-ListProjectIdsByOrganizationResponse"></a>

### ListProjectIdsByOrganizationResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_ids | [string](#string) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-project-v1-ProjectDeletionEdge"></a>

### ProjectDeletionEdge
ProjectDeletionEdge: from_service depends on to_service. Only edges between
two of the Project&#39;s destination services are returned.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| from_service | [string](#string) |  |  |
| to_service | [string](#string) |  |  |
| kind | [ProjectDeletionEdgeKind](#paas-project-v1-ProjectDeletionEdgeKind) |  |  |






<a name="paas-project-v1-ProjectDeletionSummary"></a>

### ProjectDeletionSummary
ProjectDeletionSummary is one row of the deletion list: enough to spot a
Project stuck on a FAILED task without opening GetProjectDeletion.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| name | [string](#string) |  |  |
| state | [ProjectState](#paas-project-v1-ProjectState) |  |  |
| delete_request_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| grace_period_expire_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Same meaning as GetProjectDeletionResponse.grace_period_expire_time. |
| task_counts | [ProjectDeletionTaskCounts](#paas-project-v1-ProjectDeletionTaskCounts) |  |  |
| status | [paas.common.v1.ResourceStatus](#paas-common-v1-ResourceStatus) |  | Same meaning as GetProjectDeletionResponse.status. |






<a name="paas-project-v1-ProjectDeletionTask"></a>

### ProjectDeletionTask
ProjectDeletionTask is one service&#39;s cleanup of the Project (ADR-0074 Decision 2).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  |  |
| stage | [int32](#int32) |  | stage: 0-based execution stage. Tasks in lower stages run first (dependents first, dependencies later). |
| state | [ProjectDeletionTaskState](#paas-project-v1-ProjectDeletionTaskState) |  |  |
| attempts | [int32](#int32) |  |  |
| last_error | [string](#string) |  |  |
| update_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| skipped_by | [string](#string) |  | skipped_by / skip_reason: set only for SKIPPED: the principal ID of the operator who skipped it, and the reason. |
| skip_reason | [string](#string) |  |  |






<a name="paas-project-v1-ProjectDeletionTaskCounts"></a>

### ProjectDeletionTaskCounts
ProjectDeletionTaskCounts is the number of the Project&#39;s tasks in each state.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| pending | [int32](#int32) |  |  |
| in_progress | [int32](#int32) |  |  |
| done | [int32](#int32) |  |  |
| failed | [int32](#int32) |  |  |
| skipped | [int32](#int32) |  |  |






<a name="paas-project-v1-ProjectQuotaCount"></a>

### ProjectQuotaCount



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| count | [int32](#int32) |  |  |






<a name="paas-project-v1-ReconcileQuotaRequest"></a>

### ReconcileQuotaRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| kind | [string](#string) |  | kind: one of &#34;application&#34;, &#34;function&#34; and &#34;database&#34;. |
| counts | [ProjectQuotaCount](#paas-project-v1-ProjectQuotaCount) | repeated | counts: actual numbers of the Projects that have at least one resource. |






<a name="paas-project-v1-ReconcileQuotaResponse"></a>

### ReconcileQuotaResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| drifted | [int32](#int32) |  | drifted: number of Projects whose reserved differed from the actual number. |
| corrected | [int32](#int32) |  | corrected: of those, the number whose reserved was overwritten this time. |






<a name="paas-project-v1-RecordClusterVerificationRequest"></a>

### RecordClusterVerificationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| cluster_id | [string](#string) |  |  |
| connection_fingerprint | [string](#string) |  |  |






<a name="paas-project-v1-RecordClusterVerificationResponse"></a>

### RecordClusterVerificationResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| cluster | [ClusterInfo](#paas-project-v1-ClusterInfo) |  |  |






<a name="paas-project-v1-RemoveClusterRequest"></a>

### RemoveClusterRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| cluster_id | [string](#string) |  |  |






<a name="paas-project-v1-RemoveClusterResponse"></a>

### RemoveClusterResponse







<a name="paas-project-v1-ReserveQuotaRequest"></a>

### ReserveQuotaRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| kind | [string](#string) |  | kind: currently only &#34;application&#34;. |
| delta | [int32](#int32) |  | delta: positive to reserve, negative to return. 0 is INVALID_ARGUMENT. |






<a name="paas-project-v1-ReserveQuotaResponse"></a>

### ReserveQuotaResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| reserved | [int32](#int32) |  | reserved: reserved amount of this Project&#39;s kind after the change. |






<a name="paas-project-v1-RetryProjectDeletionTaskRequest"></a>

### RetryProjectDeletionTaskRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| service_name | [string](#string) |  |  |






<a name="paas-project-v1-RetryProjectDeletionTaskResponse"></a>

### RetryProjectDeletionTaskResponse







<a name="paas-project-v1-SetClusterStateRequest"></a>

### SetClusterStateRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| cluster_id | [string](#string) |  |  |
| state | [string](#string) |  | &#34;STANDBY&#34;, &#34;ACTIVE&#34; or &#34;DRAINING&#34;. |






<a name="paas-project-v1-SetClusterStateResponse"></a>

### SetClusterStateResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| cluster | [ClusterInfo](#paas-project-v1-ClusterInfo) |  |  |






<a name="paas-project-v1-SkipProjectDeletionTaskRequest"></a>

### SkipProjectDeletionTaskRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| service_name | [string](#string) |  |  |
| reason | [string](#string) |  |  |






<a name="paas-project-v1-SkipProjectDeletionTaskResponse"></a>

### SkipProjectDeletionTaskResponse







<a name="paas-project-v1-UpdateClusterLimitsRequest"></a>

### UpdateClusterLimitsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| cluster_id | [string](#string) |  |  |
| resource | [ClusterInfo](#paas-project-v1-ClusterInfo) |  | The new values of the lines named in update_mask; every other field of the ClusterInfo is ignored. |
| update_mask | [google.protobuf.FieldMask](#google-protobuf-FieldMask) |  | The lines to change: placement_units, capacity_units, function_placement and function_capacity. A line not named stays as it is; any other path is INVALID_ARGUMENT. |






<a name="paas-project-v1-UpdateClusterLimitsResponse"></a>

### UpdateClusterLimitsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| cluster | [ClusterInfo](#paas-project-v1-ClusterInfo) |  |  |





 


<a name="paas-project-v1-ProjectDeletionEdgeKind"></a>

### ProjectDeletionEdgeKind


| Name | Number | Description |
| ---- | ------ | ----------- |
| PROJECT_DELETION_EDGE_KIND_UNSPECIFIED | 0 |  |
| PROJECT_DELETION_EDGE_KIND_HARD | 1 |  |
| PROJECT_DELETION_EDGE_KIND_SOFT | 2 |  |
| PROJECT_DELETION_EDGE_KIND_CLEANUP | 3 |  |



<a name="paas-project-v1-ProjectDeletionTaskState"></a>

### ProjectDeletionTaskState


| Name | Number | Description |
| ---- | ------ | ----------- |
| PROJECT_DELETION_TASK_STATE_UNSPECIFIED | 0 |  |
| PROJECT_DELETION_TASK_STATE_PENDING | 1 |  |
| PROJECT_DELETION_TASK_STATE_IN_PROGRESS | 2 |  |
| PROJECT_DELETION_TASK_STATE_DONE | 3 |  |
| PROJECT_DELETION_TASK_STATE_FAILED | 4 |  |
| PROJECT_DELETION_TASK_STATE_SKIPPED | 5 |  |


 

 


<a name="paas-project-v1-ProjectPlatformAdminService"></a>

### ProjectPlatformAdminService
ADR-0057. Platform operations for Operators and trusted system services (the same pattern as
IamPlatformAdminService of ADR-0023). Exposed by cmd/project-admin, but only on an internal route
that is not reachable externally (ForwardAuth with AuthN only). The guard is the is_operator
claim of the access token (ADR-0049) or a trusted system service (ADR-0125); without either,
PermissionDenied. Only ReserveQuota is restricted to trusted system services.

It takes no project_id argument. The target is always only the internal Project with a fixed ID
(ADR-0025 Decision 1), and there is no path for a caller to specify an arbitrary project (the
same least-privilege decision as ADR-0022 Decision 4).

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| EnableCoreServicesForInternalProject | [EnableCoreServicesForInternalProjectRequest](#paas-project-v1-EnableCoreServicesForInternalProjectRequest) | [EnableCoreServicesForInternalProjectResponse](#paas-project-v1-EnableCoreServicesForInternalProjectResponse) | Runs, on the internal Project with a fixed ID, the same set of CoreServiceEnablers (project_service.go) that CreateProject runs on a new Project. The internal Project does not go through CreateProject, so this is the only path that applies them. Idempotent: an already granted RoleBinding is treated as success. |
| GetProjectState | [GetProjectStateRequest](#paas-project-v1-GetProjectStateRequest) | [GetProjectStateResponse](#paas-project-v1-GetProjectStateResponse) | ADR-0074 Decision 6. Minimal read RPC for each service to check only &#34;has this Project been deleted&#34;. It returns no information about an arbitrary project such as name, creator or Organization (the same least-privilege decision as ADR-0055). The guard is trusted system services (ADR-0025) only; Operators are not covered. A nonexistent project_id gives deleted=false (not NotFound: existence must not be distinguishable). |
| CheckTaskOpen | [CheckTaskOpenRequest](#paas-project-v1-CheckTaskOpenRequest) | [CheckTaskOpenResponse](#paas-project-v1-CheckTaskOpenResponse) | Second stage of ADR-0157. Services that create Task-owned resources check before and after creation. FAILED_PRECONDITION unless it is an open (ACTIVE and before its deadline) Task of Project project_id. |
| FindMissingResources | [FindMissingResourcesRequest](#paas-project-v1-FindMissingResourcesRequest) | [FindMissingResourcesResponse](#paas-project-v1-FindMissingResourcesResponse) | ADR-0082 (decided 2026-09-30). Batch existence check for the orphan report. Of project_ids/environment_ids, returns only the IDs that do not exist and the IDs of deleted (DELETED) Projects. It returns no name, creator and so on. Up to 500 each per request (INVALID_ARGUMENT if exceeded; splitting is up to the client). An ID with an invalid format is INVALID_ARGUMENT. The guard is trusted system services only, as for GetProjectState. GetProjectState returns deleted=false for a nonexistent ID, so it cannot be used to detect Projects that vanished in a restore. |
| GetProjectOrganizations | [GetProjectOrganizationsRequest](#paas-project-v1-GetProjectOrganizationsRequest) | [GetProjectOrganizationsResponse](#paas-project-v1-GetProjectOrganizationsResponse) | ADR-0123. Batch resolution of Project -&gt; Organization membership, for Metering to copy organization_id into usage rows. Returns, as a map, only those of project_ids whose membership is known (nonexistent IDs are not included; not NotFound). DELETED (tombstone) Projects are also resolved, so that usage from before deletion can be attributed to the billed organization. It returns no name, creator and so on. Up to 500 per request (INVALID_ARGUMENT for exceeding it or for an invalid ID format; splitting is up to the client). The guard is trusted system services (ADR-0025) only. |
| ListProjectIdsByOrganization | [ListProjectIdsByOrganizationRequest](#paas-project-v1-ListProjectIdsByOrganizationRequest) | [ListProjectIdsByOrganizationResponse](#paas-project-v1-ListProjectIdsByOrganizationResponse) | ADR-0139. Returns the ids of the Projects under an Organization, so that IAM can delete the RoleBindings of a user removed from that Organization from all of them. Returns only ids, with paging (default and maximum of page_size is 500). DELETED (tombstone) Projects are included. The guard is trusted system services (ADR-0025) only. |
| GetEnvironmentPlacement | [GetEnvironmentPlacementRequest](#paas-project-v1-GetEnvironmentPlacementRequest) | [GetEnvironmentPlacementResponse](#paas-project-v1-GetEnvironmentPlacementResponse) | ADR-0132 Decision 4. IAM looks up the Project an Environment belongs to and the cluster it is placed on, from the Namespace (env-&lt;environment_id&gt;) of a Pod&#39;s SA token. Only project_id and cluster_id are returned. A nonexistent (including deleted) environment_id is NOT_FOUND: the caller fails closed. The guard is trusted system services (ADR-0025) only; Operators are not covered. |
| RetryProjectDeletionTask | [RetryProjectDeletionTaskRequest](#paas-project-v1-RetryProjectDeletionTaskRequest) | [RetryProjectDeletionTaskResponse](#paas-project-v1-RetryProjectDeletionTaskResponse) | ADR-0077 Decision 1. An operator re-drives a deletion task that became FAILED (ADR-0074 Decision 2): returns it to PENDING and resets attempts. A task that is not FAILED is FAILED_PRECONDITION, and a nonexistent task is NOT_FOUND. The guard is the is_operator claim. |
| SkipProjectDeletionTask | [SkipProjectDeletionTaskRequest](#paas-project-v1-SkipProjectDeletionTaskRequest) | [SkipProjectDeletionTaskResponse](#paas-project-v1-SkipProjectDeletionTaskResponse) | ADR-0077 Decision 1. An operator turns a deletion task that became FAILED into SKIPPED (addendum (d) of ADR-0074). SKIPPED advances the dependency order and completion check just like DONE. reason is required (empty is INVALID_ARGUMENT) and is recorded in the audit event. Other than FAILED is FAILED_PRECONDITION; nonexistent is NOT_FOUND. |
| GetProjectDeletion | [GetProjectDeletionRequest](#paas-project-v1-GetProjectDeletionRequest) | [GetProjectDeletionResponse](#paas-project-v1-GetProjectDeletionResponse) | ADR-0077 Decision 1. Returns the state and timestamps of a Project being deleted, the list of per-destination tasks (stage, state, attempts, last_error) and the dependency edges between destinations (with their kind). The guard is the is_operator claim. A Project that is not a deletion target (ACTIVE) and a nonexistent Project are NOT_FOUND. |
| ListProjectDeletions | [ListProjectDeletionsRequest](#paas-project-v1-ListProjectDeletionsRequest) | [ListProjectDeletionsResponse](#paas-project-v1-ListProjectDeletionsResponse) | ADR-0077 Decision 1. Lists the Projects targeted for deletion (DELETE_REQUESTED/DELETING/DELETED), narrowed by state_filter, with the number of tasks per state. The guard is the is_operator claim. page_size/page_token are handled as in AIP-158 (unspecified or over the limit is rounded to the default / maximum). |
| ListFiringAlerts | [ListFiringAlertsRequest](#paas-project-v1-ListFiringAlertsRequest) | [ListFiringAlertsResponse](#paas-project-v1-ListFiringAlertsResponse) | DES-24 / IMP-68. Returns the alerts currently firing (active in Alertmanager, excluding silenced and inhibited). The Operator Console dashboard uses it to show the count and names. The always-firing Watchdog is excluded. The guard is the is_operator claim. UNIMPLEMENTED if the Alertmanager endpoint is not configured. |
| ListClusters | [ListClustersRequest](#paas-project-v1-ListClustersRequest) | [ListClustersResponse](#paas-project-v1-ListClustersResponse) | ADR-0097. Returns the list of registered workload clusters (in registration order). IAM uses it to look up the JWKS from a token&#39;s `iss`, and admin services use it to learn each cluster&#39;s endpoints. The guard is trusted system services (ADR-0025) only. It contains no credentials (only the issuer, the URL of the public JWKS and the endpoints). |
| SetClusterState | [SetClusterStateRequest](#paas-project-v1-SetClusterStateRequest) | [SetClusterStateResponse](#paas-project-v1-SetClusterStateResponse) | ADR-0146. Changes the state of a workload cluster. The allowed transitions are STANDBY-&gt;ACTIVE/DRAINING, ACTIVE-&gt;DRAINING and DRAINING-&gt;ACTIVE; specifying the same state succeeds without doing anything. Other transitions, activating a cluster without a valid passed acceptance check, activating a cluster that is not in project-admin&#39;s cluster list (other than `default`), and activating `default` when this Platform is configured not to use it are FAILED_PRECONDITION. An unknown state is INVALID_ARGUMENT, an unknown cluster is NOT_FOUND, and a concurrent change gives ABORTED. The guard is a human Operator, or a trusted system service of the service group `cluster-automation` (ADR-0147). Recorded in the audit log. |
| UpdateClusterLimits | [UpdateClusterLimitsRequest](#paas-project-v1-UpdateClusterLimitsRequest) | [UpdateClusterLimitsResponse](#paas-project-v1-UpdateClusterLimitsResponse) | ADR-0146. Changes the cluster&#39;s two lines, for the total of units and for the number of Functions respectively. A line not specified is not changed (INVALID_ARGUMENT if none is specified). Negative values, and values where the placement line exceeds the reservation line, are INVALID_ARGUMENT. The reservation line can be lowered below the current reservations; existing reservations are not taken away, and later reservations are rejected. An unknown cluster is NOT_FOUND. The guard is human Operators only. Recorded in the audit log. |
| RecordClusterVerification | [RecordClusterVerificationRequest](#paas-project-v1-RecordClusterVerificationRequest) | [RecordClusterVerificationResponse](#paas-project-v1-RecordClusterVerificationResponse) | ADR-0146 / ADR-0147. Records that the acceptance check passed. The Platform does not run the check again; it accepts the caller&#39;s result. connection_fingerprint is the value of ClusterInfo at the time the check was run; if it differs from the current connection items (arch, api_server_url, oidc_issuer, jwks_url), FAILED_PRECONDITION. If the connection items change later, the pass becomes invalid. An unknown cluster is NOT_FOUND. The guard is a human Operator, or a trusted system service of the service group `cluster-automation` (ADR-0147). Recorded in the audit log. |
| RemoveCluster | [RemoveClusterRequest](#paas-project-v1-RemoveClusterRequest) | [RemoveClusterResponse](#paas-project-v1-RemoveClusterResponse) | ADR-0147. Removes from the registry a STANDBY cluster that has never had a Project. Intended for rows left over from a failed first join, for example. It only deletes the row and does not change the Platform&#39;s connection settings. `default`, a cluster still in project-admin&#39;s cluster list (the sync at startup would register it again), a cluster that is not STANDBY and a cluster that a Project refers to are FAILED_PRECONDITION. An unknown cluster is NOT_FOUND. The guard is human Operators only. Recorded in the audit log. `minerva-operator clusters remove` does this together with the steps to remove it from the connection settings. |
| ReserveQuota | [ReserveQuotaRequest](#paas-project-v1-ReserveQuotaRequest) | [ReserveQuotaResponse](#paas-project-v1-ReserveQuotaResponse) | ADR-0097 &#34;Quota and capacity&#34;. The service that creates a resource (currently Application) reserves quota before creating (delta&gt;0), and returns it on creation failure and on deletion (delta&lt;0). The reserved amount is the Project&#39;s own data, so Project Service can manage the capacity of the cluster it belongs to without knowing the number of Applications. Capacity is the total of the reservations of all Projects in the cluster; a reservation beyond the reservation line (`capacity_units`; also `function_capacity` for Functions) is RESOURCE_EXHAUSTED (cluster full). The placement line is not considered (ADR-0146). A reservation for a Project that is not ACTIVE is FAILED_PRECONDITION (returning is always allowed), a nonexistent Project is NOT_FOUND including on return, and delta 0 or an unknown kind is INVALID_ARGUMENT. Returns do not go below 0. No lock is taken, so concurrent requests can exceed the limit slightly. The guard is trusted system services (ADR-0025) only. |
| ReconcileQuota | [ReconcileQuotaRequest](#paas-project-v1-ReconcileQuotaRequest) | [ReconcileQuotaResponse](#paas-project-v1-ReconcileQuotaResponse) | IMP-21. Each service reports the actual number of resources of its kind per Project, and drift from reserved is corrected. Projects not included in the report are treated as 0. On the first observation a drift is only recorded, and reserved is overwritten when the next report observes the same number (so that a reservation in progress during reconciliation is not mistaken for a leak). Callers must report only when they could read all clusters (sending partial numbers would correct too low). The guard is trusted system services (ADR-0025) only. |

 



<a name="paas_pubsub_v1_pubsub_platform-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/pubsub/v1/pubsub_platform.proto



<a name="paas-pubsub-v1-ListAllAccountsRequest"></a>

### ListAllAccountsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  | Optional. |
| suspended_only | [bool](#bool) |  |  |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-pubsub-v1-ListAllAccountsResponse"></a>

### ListAllAccountsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| accounts | [PubSubAccount](#paas-pubsub-v1-PubSubAccount) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-pubsub-v1-PubSubAccount"></a>

### PubSubAccount



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| state | [string](#string) |  | State of the Account. PENDING/ACTIVE/DELETING. |
| suspended | [bool](#bool) |  |  |
| suspend_reason | [string](#string) |  |  |
| suspend_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-pubsub-v1-ResumeAccountRequest"></a>

### ResumeAccountRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |






<a name="paas-pubsub-v1-SuspendAccountRequest"></a>

### SuspendAccountRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| reason | [string](#string) |  | Carried on the audit event. Cannot be empty. |





 

 

 


<a name="paas-pubsub-v1-PubSubPlatformAdminService"></a>

### PubSubPlatformAdminService
pubsub-service-design.md chapter 6. Forced cut-off for operators. The tenant-facing
PubSubService is unchanged; these are separate RPCs. Callers are limited to trusted system
services (trusted_system_service claim), and CheckPermission is not used (served on the
internal-only listener, not on the public entrypoint). However, Operators can also call the
read-only ListAllAccounts (ADR-0127). Suspend/Resume are trusted-only.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListAllAccounts | [ListAllAccountsRequest](#paas-pubsub-v1-ListAllAccountsRequest) | [ListAllAccountsResponse](#paas-pubsub-v1-ListAllAccountsResponse) | Lists Accounts across all Projects. suspended_only narrows to those currently cut off. |
| SuspendAccount | [SuspendAccountRequest](#paas-pubsub-v1-SuspendAccountRequest) | [PubSubAccount](#paas-pubsub-v1-PubSubAccount) | Cuts off an Account. Pushes an Account JWT with the connection limit set to 0, which drops all connections, and refuses to issue credentials. Topics, Subscriptions and retained messages remain. reason is required. Idempotent (the first reason is kept while cut off). |
| ResumeAccount | [ResumeAccountRequest](#paas-pubsub-v1-ResumeAccountRequest) | [PubSubAccount](#paas-pubsub-v1-PubSubAccount) | Lifts the cut-off. Idempotent. |

 



<a name="paas_routing_v1_routing_platform-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/routing/v1/routing_platform.proto



<a name="paas-routing-v1-BlockHostnameRequest"></a>

### BlockHostnameRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| hostname | [string](#string) |  |  |
| reason | [string](#string) |  |  |






<a name="paas-routing-v1-BlockedHostname"></a>

### BlockedHostname



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| hostname | [string](#string) |  |  |
| reason | [string](#string) |  |  |
| create_time | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="paas-routing-v1-ForceReleaseCustomDomainRequest"></a>

### ForceReleaseCustomDomainRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| custom_domain_id | [string](#string) |  |  |
| reason | [string](#string) |  | Carried on the audit event and on the notification to the target Project. Cannot be empty. |






<a name="paas-routing-v1-ListAllCustomDomainsRequest"></a>

### ListAllCustomDomainsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| hostname | [string](#string) |  | Optional. Exact match after normalization. |
| project_id | [string](#string) |  | Optional. |
| state | [string](#string) |  | Optional. If empty, all live states. One of PENDING_DNS / PROVISIONING / ACTIVE / DNS_MISCONFIGURED / FAILED / EXPIRED / RELEASED / DELETING. |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-routing-v1-ListBlockedHostnamesRequest"></a>

### ListBlockedHostnamesRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| page_size | [int32](#int32) |  |  |
| page_token | [string](#string) |  |  |






<a name="paas-routing-v1-ListBlockedHostnamesResponse"></a>

### ListBlockedHostnamesResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| blocked_hostnames | [BlockedHostname](#paas-routing-v1-BlockedHostname) | repeated |  |
| next_page_token | [string](#string) |  |  |






<a name="paas-routing-v1-UnblockHostnameRequest"></a>

### UnblockHostnameRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| hostname | [string](#string) |  |  |






<a name="paas-routing-v1-UnblockHostnameResponse"></a>

### UnblockHostnameResponse






 

 

 


<a name="paas-routing-v1-RoutingPlatformAdminService"></a>

### RoutingPlatformAdminService
routing-service-design.md chapter 6. Abuse handling for operators. The tenant-facing
RoutingService is unchanged; these are separate RPCs. Callers are limited to trusted system
services (trusted_system_service claim), and CheckPermission is not used (served on the
internal-only listener, not on the public entrypoint).

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListAllCustomDomains | [ListAllCustomDomainsRequest](#paas-routing-v1-ListAllCustomDomainsRequest) | [ListCustomDomainsResponse](#paas-routing-v1-ListCustomDomainsResponse) | Searches live domains across all Projects. hostname is an exact match. |
| ForceReleaseCustomDomain | [ForceReleaseCustomDomainRequest](#paas-routing-v1-ForceReleaseCustomDomainRequest) | [CustomDomain](#paas-routing-v1-CustomDomain) | Deletes the CRD and sets RELEASED. reason is required. Idempotent (does nothing if already released). |
| BlockHostname | [BlockHostnameRequest](#paas-routing-v1-BlockHostnameRequest) | [BlockedHostname](#paas-routing-v1-BlockedHostname) | Makes a host name (exact match only) unclaimable. Idempotent. Existing domains are not released. |
| UnblockHostname | [UnblockHostnameRequest](#paas-routing-v1-UnblockHostnameRequest) | [UnblockHostnameResponse](#paas-routing-v1-UnblockHostnameResponse) |  |
| ListBlockedHostnames | [ListBlockedHostnamesRequest](#paas-routing-v1-ListBlockedHostnamesRequest) | [ListBlockedHostnamesResponse](#paas-routing-v1-ListBlockedHostnamesResponse) |  |

 



<a name="paas_secret_v1_secret_platform-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/secret/v1/secret_platform.proto



<a name="paas-secret-v1-AccessSecretVersionOnBehalfRequest"></a>

### AccessSecretVersionOnBehalfRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| secret_name | [string](#string) |  |  |
| version | [int32](#int32) |  | 0 means the latest enabled version. |





 

 

 


<a name="paas-secret-v1-SecretPlatformService"></a>

### SecretPlatformService
SecretPlatformService is for other control-plane services (ADR-0156). It is
served only on the internal entryPoint and no RPC here is an MCP tool.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| AccessSecretVersionOnBehalf | [AccessSecretVersionOnBehalfRequest](#paas-secret-v1-AccessSecretVersionOnBehalfRequest) | [AccessSecretVersionResponse](#paas-secret-v1-AccessSecretVersionResponse) | AccessSecretVersionOnBehalf reads one version for the principal whose token the calling service forwards in the Minerva-Subject-Authorization metadata. That principal needs secret.versions.access, and is the actor in the audit log. A token issued to an MCP client also needs the scope that allows the operation the calling service performs with the value. Only the services listed for this RPC may call it. |

 



<a name="paas_storage_v1_storage_platform-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## paas/storage/v1/storage_platform.proto



<a name="paas-storage-v1-EnsureSystemBucketRequest"></a>

### EnsureSystemBucketRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| purpose | [string](#string) |  | Lowercase alphanumerics only (no hyphens). For example &#34;blobs&#34;. |
| versioning_enabled | [bool](#bool) |  | If true, enables versioning (it cannot be disabled; ADR-0065). |






<a name="paas-storage-v1-EnsureSystemBucketResponse"></a>

### EnsureSystemBucketResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| bucket_name | [string](#string) |  | Name of the actual bucket (`sys-&lt;service_name&gt;-&lt;purpose&gt;`). |






<a name="paas-storage-v1-ExpireSystemBucketPrefixRequest"></a>

### ExpireSystemBucketPrefixRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| purpose | [string](#string) |  |  |
| prefix | [string](#string) |  | Non-empty prefix ending with &#34;/&#34; (expiring the whole bucket is not allowed). |
| expire_after_days | [int32](#int32) |  | At least 1. The minimum granularity of a rule is a day. |






<a name="paas-storage-v1-ExpireSystemBucketPrefixResponse"></a>

### ExpireSystemBucketPrefixResponse







<a name="paas-storage-v1-GetBucketReadCredentialsRequest"></a>

### GetBucketReadCredentialsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| project_id | [string](#string) |  |  |
| bucket_name | [string](#string) |  | Logical name on Storage (not the physical name). |






<a name="paas-storage-v1-GetSystemBucketCredentialsRequest"></a>

### GetSystemBucketCredentialsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| purpose | [string](#string) |  |  |
| accesses | [DataAccess](#paas-storage-v1-DataAccess) | repeated | Operations to grant. At least one is required. |
| prefix | [string](#string) |  | If non-empty, limits the credentials to under this prefix in the bucket (for example `&lt;project_id&gt;`) (IMP-11). No trailing &#34;/&#34;. Wildcards, empty segments and &#34;..&#34; are INVALID_ARGUMENT. If empty, the whole bucket (as before). |





 

 

 


<a name="paas-storage-v1-StoragePlatformAdminService"></a>

### StoragePlatformAdminService
ADR-0092. RPCs for a consuming service to create and use internal system buckets (Container
Registry blobs, Build logs, audit log archive and so on) by itself. Storage Service does not know
the names or purposes of the consuming services.

Callers are limited to trusted system services (trusted_system_service claim).
The guard is whether the Caller has a verified service_name; CheckPermission is not used (served
on the same internal-only listener as ServiceOperatorService, not on the public entrypoint).
The bucket name is `sys-&lt;caller&#39;s service_name&gt;-&lt;purpose&gt;`, and service_name is taken from the
authenticated Caller, not from a request field. A caller can touch only the buckets in its own
namespace. There is no RPC to delete a bucket.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| EnsureSystemBucket | [EnsureSystemBucketRequest](#paas-storage-v1-EnsureSystemBucketRequest) | [EnsureSystemBucketResponse](#paas-storage-v1-EnsureSystemBucketResponse) | Idempotent. If already created, does nothing and returns the same bucket name. |
| GetSystemBucketCredentials | [GetSystemBucketCredentialsRequest](#paas-storage-v1-GetSystemBucketCredentialsRequest) | [GetStorageCredentialsResponse](#paas-storage-v1-GetStorageCredentialsResponse) | Returns temporary credentials narrowed to the caller&#39;s own bucket and the requested operations (AWS STS standard format). |
| ExpireSystemBucketPrefix | [ExpireSystemBucketPrefixRequest](#paas-storage-v1-ExpireSystemBucketPrefixRequest) | [ExpireSystemBucketPrefixResponse](#paas-storage-v1-ExpireSystemBucketPrefixResponse) | Adds a lifecycle rule that expires (deletes) objects under the given prefix of the caller&#39;s own bucket after the given number of days. Used to clean up remnants of deleted resources (for example, backups of a deleted Database). Idempotent; does nothing if a rule already exists for the same prefix. Old rules past their expiry are tidied up here at the same time (so that the limit on the number of rules is not exceeded). |
| GetBucketReadCredentials | [GetBucketReadCredentialsRequest](#paas-storage-v1-GetBucketReadCredentialsRequest) | [GetStorageCredentialsResponse](#paas-storage-v1-GetStorageCredentialsResponse) | Returns read-only temporary credentials for one tenant bucket of a Project. The off-cluster replication Job (OPS-03, ADR-0137) uses it to read the audit archive bucket. The credentials are limited to one bucket and to reading, and do not include write or delete. Callers are limited to the platform-automation service group (PlatformBindingPolicy). Not made an MCP tool. |

 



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

