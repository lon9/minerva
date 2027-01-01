package orchestrator

import (
	"fmt"
	"slices"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// SecretReaderServices are the Platform controllers that read Secrets in Environment Namespaces
// (IMP-14). Their ClusterRoles carry no Secret read: the EnvironmentReconciler binds the
// env-secret-reader-<service> role in each env Namespace instead, so a read outside an
// Environment (kube-system, paas-system) is not granted. Writes stay cluster-wide in the
// ClusterRoles and are confined to env- Namespaces by the confine-controller-writes policy.
// deploy/helm/workload-rbac must define exactly these roles.
var SecretReaderServices = []string{"build-controller", "config-admin", "database-admin", "kv-admin"}

const secretReaderRolePrefix = "env-secret-reader-"

// SecretReaderRole is the ClusterRole that grants service its Secret reads, bound per Namespace.
func SecretReaderRole(service string) string { return secretReaderRolePrefix + service }

func secretReaderBindingName(service string) string { return SecretReaderRole(service) }

// validateSecretReaders requires a usable subject for every service in SecretReaderServices and
// nothing else: a missing one would leave that controller unable to read, silently.
func validateSecretReaders(readers map[string]rbacv1.Subject) error {
	for service := range readers {
		if !slices.Contains(SecretReaderServices, service) {
			return fmt.Errorf("orchestrator config: SecretReaders has unknown service %q", service)
		}
	}
	for _, service := range SecretReaderServices {
		s, ok := readers[service]
		switch {
		case !ok:
			return fmt.Errorf("orchestrator config: SecretReaders is missing %q", service)
		case s.Name == "":
			return fmt.Errorf("orchestrator config: SecretReaders[%q] needs a name", service)
		case s.Kind == rbacv1.ServiceAccountKind && s.Namespace == "":
			return fmt.Errorf("orchestrator config: SecretReaders[%q] is a ServiceAccount and needs a namespace", service)
		case s.Kind != rbacv1.ServiceAccountKind && s.Kind != rbacv1.UserKind:
			return fmt.Errorf("orchestrator config: SecretReaders[%q] kind %q must be ServiceAccount or User", service, s.Kind)
		}
	}
	return nil
}

// buildSecretReaderBindings returns one RoleBinding per controller in SecretReaderServices.
func buildSecretReaderBindings(ns string, cfg Config) []*rbacv1.RoleBinding {
	out := make([]*rbacv1.RoleBinding, 0, len(SecretReaderServices))
	for _, service := range SecretReaderServices {
		subject := cfg.SecretReaders[service]
		if subject.Kind == rbacv1.UserKind {
			// The apiserver rejects a namespace on a User subject.
			subject.APIGroup = rbacv1.GroupName
			subject.Namespace = ""
		}
		out = append(out, &rbacv1.RoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: secretReaderBindingName(service), Namespace: ns},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: SecretReaderRole(service)},
			Subjects:   []rbacv1.Subject{subject},
		})
	}
	return out
}
