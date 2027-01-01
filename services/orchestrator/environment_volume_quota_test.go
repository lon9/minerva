package orchestrator

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func volumeOfSize(name string, gb int32) paasv1beta1.Volume {
	return paasv1beta1.Volume{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       paasv1beta1.VolumeSpec{Name: name, SizeGB: gb},
	}
}

func rwxOfSize(name string, gb int32) paasv1beta1.Volume {
	v := volumeOfSize(name, gb)
	v.Spec.AccessMode = paasv1beta1.VolumeAccessModeReadWriteMany
	return v
}

func baseQuota() corev1.ResourceList {
	return corev1.ResourceList{
		corev1.ResourcePersistentVolumeClaims: resource.MustParse("0"),
		corev1.ResourceRequestsStorage:        resource.MustParse("0"),
	}
}

func TestAddVolumeQuota(t *testing.T) {
	tests := []struct {
		name        string
		volumes     []paasv1beta1.Volume
		wantClaims  string
		wantStorage string
	}{
		{"no volumes keeps the Environment at zero claims", nil, "0", "0"},
		{"one volume adds one claim and its size", []paasv1beta1.Volume{volumeOfSize("a", 10)}, "1", "10Gi"},
		{"a ReadWriteMany volume counts like a ReadWriteOnce one", []paasv1beta1.Volume{volumeOfSize("a", 10), rwxOfSize("b", 5)}, "2", "15Gi"},
		{"volumes add up", []paasv1beta1.Volume{volumeOfSize("a", 10), volumeOfSize("b", 5)}, "2", "15Gi"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			hard := baseQuota()

			// Act
			addVolumeQuota(hard, tt.volumes)

			// Assert
			claims, storage := hard[corev1.ResourcePersistentVolumeClaims], hard[corev1.ResourceRequestsStorage]
			require.Zero(t, claims.Cmp(resource.MustParse(tt.wantClaims)), "claims = %s", claims.String())
			require.Zero(t, storage.Cmp(resource.MustParse(tt.wantStorage)), "storage = %s", storage.String())
		})
	}
}

func TestAddVolumeQuota_stacksOnTopOfDatabaseQuota(t *testing.T) {
	// Arrange: a Database already added its PVC and storage
	hard := baseQuota()
	addDatabaseQuota(hard, []paasv1beta1.Database{{Spec: paasv1beta1.DatabaseSpec{Plan: paasv1beta1.DatabasePlanNano, StorageGB: 5}}})

	// Act
	addVolumeQuota(hard, []paasv1beta1.Volume{volumeOfSize("a", 10)})

	// Assert
	claims, storage := hard[corev1.ResourcePersistentVolumeClaims], hard[corev1.ResourceRequestsStorage]
	require.Zero(t, claims.Cmp(resource.MustParse("2")))
	require.Zero(t, storage.Cmp(resource.MustParse("15Gi")))
}
