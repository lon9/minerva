package admin

import (
	"encoding/json"

	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/rbac"
)

// auditMetadata encodes fields as an event's metadata JSON.
func auditMetadata(fields map[string]any) string {
	b, err := json.Marshal(fields)
	if err != nil {
		return ""
	}
	return string(b)
}

// nameMetadata is the metadata of an event about something with a name.
func nameMetadata(name string) string {
	return auditMetadata(map[string]any{"name": truncateUTF8(name, maxAuditFieldBytes)})
}

// permissionKeysMetadata is the metadata of a custom role's create or update:
// what the role grants is what makes the event worth having.
func permissionKeysMetadata(name string, keys []string) string {
	n := min(len(keys), maxAuditPermissionKeys)
	bounded := make([]string, n)
	for i := range n {
		bounded[i] = truncateUTF8(keys[i], maxAuditKeyBytes)
	}
	fields := map[string]any{"name": truncateUTF8(name, maxAuditFieldBytes), "permission_keys": bounded}
	if len(keys) > n {
		fields["permission_keys_total"] = len(keys)
	}
	if encoded, err := json.Marshal(bounded); err != nil || len(encoded) > maxAuditKeysJSONBytes {
		// Keys that escape to many times their length: keep the event, and say
		// how many keys it had rather than which.
		delete(fields, "permission_keys")
		fields["permission_keys_total"] = len(keys)
	}
	return auditMetadata(fields)
}

// memberMetadata is the metadata of a group membership change.
func memberMetadata(member rbac.Principal) string {
	return auditMetadata(map[string]any{
		"member_type": principalTypeName(member.Type),
		"member_id":   truncateUTF8(member.ID, maxAuditFieldBytes),
	})
}

// roleBindingMetadata is the metadata of a role binding's create or delete.
func roleBindingMetadata(principal rbac.Principal, roleID string) string {
	return auditMetadata(map[string]any{
		"principal_type": principalTypeName(principal.Type),
		"principal_id":   truncateUTF8(principal.ID, maxAuditFieldBytes),
		"role_id":        truncateUTF8(roleID, maxAuditFieldBytes),
	})
}

// accessRequestMetadata is the metadata of an access request decision.
func accessRequestMetadata(requester rbac.Principal, requestedRoleID string) string {
	return auditMetadata(map[string]any{
		"requester_type":    principalTypeName(requester.Type),
		"requester_id":      truncateUTF8(requester.ID, maxAuditFieldBytes),
		"requested_role_id": truncateUTF8(requestedRoleID, maxAuditFieldBytes),
	})
}

// trustedSystemServiceMetadata is the metadata of a trusted system service's
// registration: what the service is called and where its catalog is served from
// is what an Operator is vouching for.
func trustedSystemServiceMetadata(serviceName, operatorEndpoint, serviceGroup string, registryUpdated bool) string {
	fields := map[string]any{
		"service_name":      truncateUTF8(serviceName, maxAuditFieldBytes),
		"operator_endpoint": truncateUTF8(operatorEndpoint, maxAuditFieldBytes),
	}
	if serviceGroup != "" {
		fields["service_group"] = truncateUTF8(serviceGroup, maxAuditFieldBytes)
	}
	if registryUpdated {
		fields["registry_updated"] = true
	}
	return auditMetadata(fields)
}

// registryUpdatedMetadata is the metadata of a trusted system service RPC that
// failed after its registry write (see ErrRegistryUpdated): the error outcome
// stands, and this says the service's trust changed anyway.
func registryUpdatedMetadata() string {
	return auditMetadata(map[string]any{"registry_updated": true})
}

// internalServiceAccountMetadata is the metadata of an internal service account's
// creation. alreadyExisted is recorded only once the operation has answered: a
// re-run finds the account and issues no secret, and must not read as a second
// creation. The client secret is never recorded.
func internalServiceAccountMetadata(name string, alreadyExisted *bool) string {
	fields := map[string]any{"name": truncateUTF8(name, maxAuditFieldBytes)}
	if alreadyExisted != nil {
		fields["already_existed"] = *alreadyExisted
	}
	return auditMetadata(fields)
}

func principalTypeName(t rbac.PrincipalType) string {
	switch t {
	case rbac.PrincipalServiceAccount:
		return "service_account"
	case rbac.PrincipalGroup:
		return "group"
	case rbac.PrincipalProjectAgent:
		return "project_agent"
	default:
		return "user"
	}
}

// truncateUTF8 cuts s to at most max bytes without splitting a rune.
func truncateUTF8(s string, max int) string {
	return idfmt.TruncateUTF8(s, max)
}
