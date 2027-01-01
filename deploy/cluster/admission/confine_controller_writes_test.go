package admission

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	confinePolicyFile = "confine-controller-writes.yaml"
	buildControllerSA = "system:serviceaccount:build:build-controller"
	configAdminSA     = "system:serviceaccount:config:config-admin"
	applicationAdmSA  = "system:serviceaccount:application:application-admin"
)

func secretIn(ns, name string) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}}
}

func podIn(ns, name string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "example.invalid/c:1"}}},
	}
}

// waitConfining blocks until the freshly created policy denies a probe write.
func waitConfining(t *testing.T, c client.Client) {
	t.Helper()
	for i := 0; ; i++ {
		err := c.Create(context.Background(), secretIn("kube-system", "probe-"+string(rune('a'+i%26))+string(rune('a'+i/26))))
		if err != nil {
			return
		}
		if i > 60 {
			t.Fatal("policy never started enforcing")
		}
		waitBriefly()
	}
}

func TestConfineControllerWrites(t *testing.T) {
	// Arrange
	cfg := startBuildCluster(t)
	admin := clientAs(t, cfg, "admin")
	ctx := context.Background()
	for _, ns := range []string{"env-a", "kube-system", "paas-system"} {
		if ns != "kube-system" {
			require.NoError(t, admin.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}))
		}
	}
	applyPolicyFile(t, admin, confinePolicyFile)
	waitConfining(t, clientAs(t, cfg, buildControllerSA))

	tests := []struct {
		name    string
		user    string
		obj     client.Object
		wantErr bool
	}{
		{"build-controller writes a Secret in an env Namespace", buildControllerSA, secretIn("env-a", "s1"), false},
		{"build-controller creates a Pod in an env Namespace", buildControllerSA, podIn("env-a", "p1"), false},
		{"build-controller cannot write a Secret in kube-system", buildControllerSA, secretIn("kube-system", "s2"), true},
		{"build-controller cannot create a Pod in kube-system", buildControllerSA, podIn("kube-system", "p2"), true},
		{"build-controller cannot write in the platform Namespace", buildControllerSA, secretIn("paas-system", "s3"), true},
		{"config-admin cannot write a Secret in kube-system", configAdminSA, secretIn("kube-system", "s4"), true},
		{"config-admin cannot write in the platform Namespace", configAdminSA, secretIn("paas-system", "s5"), true},
		{"application-admin keeps its webhook secrets in the platform Namespace", applicationAdmSA, secretIn("paas-system", "s6"), false},
		{"application-admin cannot write a Secret in kube-system", applicationAdmSA, secretIn("kube-system", "s7"), true},
		{"application-admin cannot create a Pod in the platform Namespace", applicationAdmSA, podIn("paas-system", "p3"), true},
		{"another identity is not confined by this policy", "system:serviceaccount:kube-system:other", secretIn("kube-system", "s8"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			err := clientAs(t, cfg, tt.user).Create(ctx, tt.obj)

			// Assert
			if tt.wantErr {
				require.Error(t, err)
				require.Contains(t, err.Error(), "SEC-011")
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestConfineControllerWrites_alsoCoversDeleteAndUpdate(t *testing.T) {
	// Arrange
	cfg := startBuildCluster(t)
	admin := clientAs(t, cfg, "admin")
	ctx := context.Background()
	victim := secretIn("kube-system", "victim")
	require.NoError(t, admin.Create(ctx, victim))
	applyPolicyFile(t, admin, confinePolicyFile)
	waitConfining(t, clientAs(t, cfg, buildControllerSA))
	controller := clientAs(t, cfg, buildControllerSA)

	// Act
	updateErr := controller.Update(ctx, secretIn("kube-system", "victim"))
	deleteErr := controller.Delete(ctx, victim)

	// Assert
	require.Error(t, updateErr)
	require.Error(t, deleteErr)
	require.NoError(t, admin.Get(ctx, client.ObjectKeyFromObject(victim), &corev1.Secret{}), "the Secret is still there")
}

func TestConfineControllerWrites_buildControllerMayOnlyAnnotateAPod(t *testing.T) {
	// Arrange
	cfg := startBuildCluster(t)
	admin := clientAs(t, cfg, "admin")
	ctx := context.Background()
	require.NoError(t, admin.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "env-a"}}))
	require.NoError(t, admin.Create(ctx, podIn("env-a", "p")))
	applyPolicyFile(t, admin, confinePolicyFile)
	waitConfining(t, clientAs(t, cfg, buildControllerSA))
	controller := clientAs(t, cfg, buildControllerSA)

	tests := []struct {
		name    string
		patch   string
		wantErr bool
	}{
		{"an annotation", `{"metadata":{"annotations":{"paas.dev/push-credentials-issued":"true"}}}`, false},
		{"a label", `{"metadata":{"labels":{"paas.dev/workload-kind":"database"}}}`, true},
		{"a container image", `{"spec":{"containers":[{"name":"c","image":"example.invalid/other:1"}]}}`, true},
		{"a finalizer", `{"metadata":{"finalizers":["paas.dev/keep"]}}`, true},
		{"an owner", `{"metadata":{"ownerReferences":[{"apiVersion":"v1","kind":"ConfigMap","name":"x","uid":"u"}]}}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pod := podIn("env-a", "p")

			// Act
			err := controller.Patch(ctx, pod, client.RawPatch(types.StrategicMergePatchType, []byte(tt.patch)))

			// Assert
			if tt.wantErr {
				require.Error(t, err)
				require.Contains(t, err.Error(), "only the annotations")
				return
			}
			require.NoError(t, err)
		})
	}
}

func waitBriefly() { time.Sleep(500 * time.Millisecond) }
