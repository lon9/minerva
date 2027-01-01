package main

import (
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func TestBuildCellClient_buildsFromTheSecretKeys(t *testing.T) {
	spec := paasv1beta1.StorageCellSpec{S3Endpoint: "http://seaweedfs-s3.storage:8333", PublicS3Endpoint: "https://s3.example"}

	got, err := buildCellClient(spec, map[string][]byte{"s3-access-key": []byte("a"), "s3-secret-key": []byte("s")})

	require.NoError(t, err)
	require.NotNil(t, got.Backend)
	require.NotNil(t, got.Usage)
	require.Equal(t, "https://s3.example", got.PublicS3Endpoint)
}

func TestBuildCellClient_rejectsASecretWithoutTheS3Keys(t *testing.T) {
	spec := paasv1beta1.StorageCellSpec{S3Endpoint: "http://seaweedfs-s3.storage:8333"}

	_, err := buildCellClient(spec, map[string][]byte{"s3-access-key": []byte("a")})

	require.ErrorContains(t, err, "s3-secret-key")
}
