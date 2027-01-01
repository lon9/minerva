package v1beta1_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func newStorageCell() *paasv1beta1.StorageCell {
	return &paasv1beta1.StorageCell{
		ObjectMeta: metav1.ObjectMeta{Name: "default"},
		Spec: paasv1beta1.StorageCellSpec{
			S3Endpoint: "http://s3:8333", STSEndpoint: "http://s3:8333", PublicS3Endpoint: "https://s3.example.com",
			State: paasv1beta1.StorageCellActive, Weight: 1,
			CredentialsSecretRef: paasv1beta1.StorageCellSecretRef{Name: "cell-default", Namespace: "paas-system"},
		},
	}
}

func TestStorageCellCRD_acceptsValidCell(t *testing.T) {
	c := startCRDEnvtest(t)

	require.NoError(t, c.Create(context.Background(), newStorageCell()))
}

func TestStorageCellCRD_rejectsInvalidSpec(t *testing.T) {
	cases := map[string]func(*paasv1beta1.StorageCell){
		"missing s3Endpoint":       func(s *paasv1beta1.StorageCell) { s.Spec.S3Endpoint = "" },
		"missing stsEndpoint":      func(s *paasv1beta1.StorageCell) { s.Spec.STSEndpoint = "" },
		"missing publicS3Endpoint": func(s *paasv1beta1.StorageCell) { s.Spec.PublicS3Endpoint = "" },
		"unknown state":            func(s *paasv1beta1.StorageCell) { s.Spec.State = "Bogus" },
		"zero weight":              func(s *paasv1beta1.StorageCell) { s.Spec.Weight = 0 },
		"negative weight":          func(s *paasv1beta1.StorageCell) { s.Spec.Weight = -1 },
		"missing secret name":      func(s *paasv1beta1.StorageCell) { s.Spec.CredentialsSecretRef.Name = "" },
		"missing secret namespace": func(s *paasv1beta1.StorageCell) { s.Spec.CredentialsSecretRef.Namespace = "" },
	}
	c := startCRDEnvtest(t)
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			cell := newStorageCell()
			cell.Name = "x" + string(rune('a'+len(name)%20)) + "-" + string(rune('a'+len(name)/3%20))
			mutate(cell)

			require.Error(t, c.Create(context.Background(), cell))
		})
	}
}
