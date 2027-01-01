package orchestratortest

import rbacv1 "k8s.io/api/rbac/v1"

// SecretReaders gives every service in names (orchestrator.SecretReaderServices) a ServiceAccount
// subject, so an Environment's per-Namespace RoleBindings (IMP-14) are valid in a test cluster.
func SecretReaders(names []string) map[string]rbacv1.Subject {
	out := make(map[string]rbacv1.Subject, len(names))
	for _, n := range names {
		out[n] = rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "paas-test", Name: n}
	}
	return out
}
