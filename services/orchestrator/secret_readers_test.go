package orchestrator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestBuildSecretReaderBindings_bindsEachControllerToItsOwnReadRoleInTheNamespace(t *testing.T) {
	// Arrange
	cfg := validConfig()

	// Act
	got := buildSecretReaderBindings("env-e1", cfg)

	// Assert
	require.Len(t, got, len(SecretReaderServices))
	for _, rb := range got {
		require.Equal(t, "env-e1", rb.Namespace)
		require.Equal(t, "ClusterRole", rb.RoleRef.Kind)
		require.Len(t, rb.Subjects, 1)
	}
	byRole := map[string]rbacv1.Subject{}
	for _, rb := range got {
		byRole[rb.RoleRef.Name] = rb.Subjects[0]
	}
	for _, svc := range SecretReaderServices {
		require.Equal(t, cfg.SecretReaders[svc], byRole[SecretReaderRole(svc)], svc)
	}
}

func TestConfigValidate_rejectsMissingOrIncompleteSecretReaders(t *testing.T) {
	cases := map[string]func(*Config){
		"none":                func(c *Config) { c.SecretReaders = nil },
		"one service missing": func(c *Config) { delete(c.SecretReaders, "config-admin") },
		"unknown service":     func(c *Config) { c.SecretReaders["routing-admin"] = rbacv1.Subject{Kind: "User", Name: "x"} },
		"empty name":          func(c *Config) { c.SecretReaders["config-admin"] = rbacv1.Subject{Kind: "User"} },
		"service account no ns": func(c *Config) {
			c.SecretReaders["config-admin"] = rbacv1.Subject{Kind: "ServiceAccount", Name: "config-admin"}
		},
		"unsupported subject kind": func(c *Config) { c.SecretReaders["config-admin"] = rbacv1.Subject{Kind: "Group", Name: "g"} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := validConfig()
			mutate(&cfg)
			require.Error(t, cfg.Validate())
		})
	}
}

func TestEnvironmentReconciler_grantsSecretReadsPerNamespaceAndRevertsEdits(t *testing.T) {
	// Arrange
	c := startEnvtest(t)
	env := createEnv(t, c, "e9", "p1")
	require.NoError(t, reconcileEnv(t, c, env))
	ctx := context.Background()
	key := types.NamespacedName{Namespace: "env-e9", Name: secretReaderBindingName("config-admin")}

	var rb rbacv1.RoleBinding
	require.NoError(t, c.Get(ctx, key, &rb))
	require.Equal(t, SecretReaderRole("config-admin"), rb.RoleRef.Name)

	// Act: someone adds a subject by hand, then the next reconcile runs.
	rb.Subjects = append(rb.Subjects, rbacv1.Subject{Kind: "User", APIGroup: rbacv1.GroupName, Name: "intruder"})
	require.NoError(t, c.Update(ctx, &rb))
	require.NoError(t, reconcileEnv(t, c, env))

	// Assert
	var after rbacv1.RoleBinding
	require.NoError(t, c.Get(ctx, key, &after))
	require.Equal(t, []rbacv1.Subject{validConfig().SecretReaders["config-admin"]}, after.Subjects)
	var all rbacv1.RoleBindingList
	require.NoError(t, c.List(ctx, &all, client.InNamespace("env-e9")))
	require.Len(t, all.Items, len(SecretReaderServices))
}

func TestBuildSecretReaderBindings_aUserSubjectCarriesNoNamespace(t *testing.T) {
	// Arrange
	cfg := validConfig()
	cfg.SecretReaders["config-admin"] = rbacv1.Subject{Kind: rbacv1.UserKind, Namespace: "config", Name: "platform:system:serviceaccount:config:config-admin"}

	// Act
	var got rbacv1.Subject
	for _, rb := range buildSecretReaderBindings("env-e1", cfg) {
		if rb.RoleRef.Name == SecretReaderRole("config-admin") {
			got = rb.Subjects[0]
		}
	}

	// Assert
	require.Equal(t, rbacv1.Subject{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "platform:system:serviceaccount:config:config-admin"}, got)
}
