package admission

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	workspacePolicyFile = "confine-workspace-pods.yaml"
	// The namespace the chart renders with by default.
	orchestratorSA = "system:serviceaccount:paas-system:orchestrator"
	otherSA        = "system:serviceaccount:kube-system:other"
)

func workspaceLabelled(name, ns, network string) *corev1.Pod {
	p := podIn(ns, name)
	p.Labels = map[string]string{"paas.dev/workload-kind": "workspace", "paas.dev/workspace-network": network, "paas.dev/workspace-id": name}
	return p
}

// withLabel returns the Pod with one more label (ADR-0174).
func withLabel(p *corev1.Pod, key, value string) *corev1.Pod {
	p.Labels[key] = value
	return p
}

func TestConfineWorkspacePods(t *testing.T) {
	cfg := startBuildCluster(t)
	admin := clientAs(t, cfg, "admin")
	ctx := context.Background()
	for _, ns := range []string{"env-a", "paas-system"} {
		require.NoError(t, admin.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}))
	}
	applyPolicyFile(t, admin, workspacePolicyFile)
	// The policy takes effect a moment after it is created.
	for i := 0; ; i++ {
		probe := podIn("env-a", "ws-probe"+string(rune('a'+i%26))+string(rune('a'+i/26)))
		if err := clientAs(t, cfg, otherSA).Create(ctx, probe); err != nil {
			break
		}
		require.Less(t, i, 60, "policy never started enforcing")
		waitBriefly()
	}

	tests := []struct {
		name    string
		user    string
		pod     *corev1.Pod
		wantErr bool
	}{
		{"orchestrator creates a closed workspace Pod", orchestratorSA, workspaceLabelled("ws-a", "env-a", "none"), false},
		{"orchestrator creates an internet workspace Pod", orchestratorSA, workspaceLabelled("ws-b", "env-a", "internet"), false},
		{"orchestrator creates a workspace Pod with application access", orchestratorSA, withLabel(workspaceLabelled("ws-g", "env-a", "none"), "paas.dev/workspace-access", "true"), false},
		{"the access label is true or absent", orchestratorSA, withLabel(workspaceLabelled("ws-h", "env-a", "none"), "paas.dev/workspace-access", "false"), true},
		{"the id label is the Pod's own name", orchestratorSA, withLabel(workspaceLabelled("ws-i", "env-a", "none"), "paas.dev/workspace-id", "ws-a"), true},
		{"nobody else creates a ws- Pod", otherSA, workspaceLabelled("ws-c", "env-a", "none"), true},
		{"a ws- Pod needs the workspace label", orchestratorSA, podIn("env-a", "ws-d"), true},
		{"a ws- Pod needs a known network", orchestratorSA, workspaceLabelled("ws-e", "env-a", "lan"), true},
		{"orchestrator creates no other Pod", orchestratorSA, podIn("env-a", "app-x"), true},
		{"orchestrator creates no Pod outside env Namespaces", orchestratorSA, workspaceLabelled("ws-f", "paas-system", "none"), true},
		{"other Pods of other identities are untouched", otherSA, podIn("env-a", "app-y"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := clientAs(t, cfg, tt.user).Create(ctx, tt.pod)

			if tt.wantErr {
				require.ErrorContains(t, err, "ADR-0161")
				return
			}
			require.NoError(t, err)
		})
	}

	t.Run("the labels the policies select on cannot change", func(t *testing.T) {
		for name, patch := range map[string]string{
			"network opened":  `{"metadata":{"labels":{"paas.dev/workspace-network":"internet"}}}`,
			"network removed": `{"metadata":{"labels":{"paas.dev/workspace-network":null}}}`,
			"kind removed":    `{"metadata":{"labels":{"paas.dev/workload-kind":null}}}`,
			"id changed":      `{"metadata":{"labels":{"paas.dev/workspace-id":"ws-other"}}}`,
		} {
			pod := podIn("env-a", "ws-a")
			err := admin.Patch(ctx, pod, client.RawPatch("application/merge-patch+json", []byte(patch)))
			require.ErrorContains(t, err, "ADR-0161", name)
		}
		require.NoError(t, admin.Patch(ctx, podIn("env-a", "ws-a"),
			client.RawPatch("application/merge-patch+json", []byte(`{"metadata":{"labels":{"other":"x"}}}`))))
	})

	t.Run("the access label cannot be added or removed", func(t *testing.T) {
		for name, patch := range map[string]string{
			"access added":   `{"metadata":{"labels":{"paas.dev/workspace-access":"true"}}}`,
			"access removed": `{"metadata":{"labels":{"paas.dev/workspace-access":null}}}`,
		} {
			pod := podIn("env-a", "ws-g")
			if name == "access added" {
				pod = podIn("env-a", "ws-a")
			}
			err := admin.Patch(ctx, pod, client.RawPatch("application/merge-patch+json", []byte(patch)))
			require.ErrorContains(t, err, "ADR-0174", name)
		}
	})

	t.Run("orchestrator deletes workspace Pods only", func(t *testing.T) {
		orchestrator := clientAs(t, cfg, orchestratorSA)
		require.ErrorContains(t, orchestrator.Delete(ctx, podIn("env-a", "app-y")), "ADR-0161")
		require.NoError(t, orchestrator.Delete(ctx, podIn("env-a", "ws-a")))
	})
}
