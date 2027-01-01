package devcluster

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	// DeletionGracePeriod (30 days) is a constant of Project Service, so the test expires it by
	// moving delete_requested_at back instead of waiting.
	kindProjectDBNamespace = "postgres"
	kindProjectDBPod       = "postgres-1"
	kindPurgeWait          = 5 * time.Minute
	kindPurgePoll          = 5 * time.Second
)

// TestFunctionCustomDomainOnKindStack_ProjectDeletionReleasesTheServedDomain deletes a Project whose
// Function is served on an ACTIVE custom domain and checks that routing releases the claim and
// removes the CustomDomain, IngressRoute, Certificate and TLS Secret from the Environment namespace.
func TestFunctionCustomDomainOnKindStack_ProjectDeletionReleasesTheServedDomain(t *testing.T) {
	// Arrange
	kubeconfig := devClusterKubeconfig(t)
	if _, err := exec.LookPath("kubectl"); err != nil {
		t.Skipf("kubectl is required: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	s := connectPubsubStack(ctx, t)
	d := deployHelloFunction(ctx, t, s)
	_, err := s.api.Project.EnableService(ctx, d.projectID, "routing")
	require.NoError(t, err)
	_, domain := claimFunctionDomainUntilActive(ctx, t, s, d)
	namespace := "env-" + d.environment.EnvironmentId
	name := "cd-" + domain.CustomDomainId
	owned := map[string]string{
		"customdomain.paas.dev":       name,
		"ingressroute.traefik.io":     name,
		"certificate.cert-manager.io": name,
		"secret":                      name + "-tls",
	}
	for resource, resourceName := range owned {
		require.Eventually(t, func() bool { return kubectlExists(kubeconfig, namespace, resource, resourceName) },
			time.Minute, kindPurgePoll, "%s/%s should exist while the domain is ACTIVE", resource, resourceName)
	}

	// Act
	require.NoError(t, s.api.Project.DeleteProject(ctx, d.projectID))
	expireProjectGracePeriod(t, kubeconfig, d.projectID)

	// Assert
	for resource, resourceName := range owned {
		require.Eventually(t, func() bool { return !kubectlExists(kubeconfig, namespace, resource, resourceName) },
			kindPurgeWait, kindPurgePoll, "%s/%s is still present after the Project was deleted", resource, resourceName)
	}
}

func kubectlExists(kubeconfig, namespace, resource, name string) bool {
	out, err := exec.Command("kubectl", "--kubeconfig", kubeconfig, "-n", namespace, "get", resource, name, "--ignore-not-found", "-o", "name").Output()
	return err == nil && strings.TrimSpace(string(out)) != ""
}

// expireProjectGracePeriod makes a DELETE_REQUESTED e2e Project eligible for the deletion cascade.
// The name filter keeps it from touching anything but a Project the e2e suite created.
func expireProjectGracePeriod(t *testing.T, kubeconfig, projectID string) {
	t.Helper()
	query := fmt.Sprintf("update projects set delete_requested_at = now() - interval '31 days' where id = '%s' and state = 'DELETE_REQUESTED' and name like 'e2e-%%'", projectID)
	out, err := exec.Command("kubectl", "--kubeconfig", kubeconfig, "-n", kindProjectDBNamespace, "exec", kindProjectDBPod, "-c", "postgres", "--",
		"psql", "-U", "postgres", "-d", "project", "-tAc", query).CombinedOutput()
	require.NoError(t, err, "expire grace period: %s", out)
	require.Contains(t, string(out), "UPDATE 1", "the Project was not in DELETE_REQUESTED or is not an e2e Project")
}
