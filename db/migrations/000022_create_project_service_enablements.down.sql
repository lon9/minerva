REVOKE SELECT (service_name, enablement) ON trusted_system_services FROM iam_authz_readonly;
REVOKE SELECT ON project_states FROM iam_authz_readonly;
DROP TABLE project_service_enablements;
