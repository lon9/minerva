package kubeclient

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func TestNewSchemeKnowsCoreAndPaasTypes(t *testing.T) {
	scheme, err := NewScheme()
	if err != nil {
		t.Fatalf("NewScheme: %v", err)
	}
	if !scheme.Recognizes(appsv1.SchemeGroupVersion.WithKind("Deployment")) {
		t.Error("scheme does not recognise apps/v1 Deployment")
	}
	if !scheme.Recognizes(schema.GroupVersionKind{Group: paasv1beta1.GroupVersion.Group, Version: paasv1beta1.GroupVersion.Version, Kind: "Application"}) {
		t.Error("scheme does not recognise the paas Application kind")
	}
}

func TestNewFailsClearlyWithoutKubernetesConfig(t *testing.T) {
	t.Setenv("KUBECONFIG", t.TempDir()+"/missing")
	t.Setenv("HOME", t.TempDir())
	if _, err := New(); err == nil {
		t.Fatal("New succeeded without any kubernetes config")
	}
}
