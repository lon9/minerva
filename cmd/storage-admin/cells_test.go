package main

import (
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func stsSecret() map[string][]byte {
	return map[string][]byte{"sts-access-key": []byte("a"), "sts-secret-key": []byte("s"), "sts-role-arn": []byte("arn:aws:iam::role/TenantAccess")}
}

func cellSpec(public string) paasv1beta1.StorageCellSpec {
	return paasv1beta1.StorageCellSpec{S3Endpoint: "http://s3:8333", STSEndpoint: "http://s3:8333", PublicS3Endpoint: public}
}

func TestBuildCellClient_buildsFromTheSTSKeys(t *testing.T) {
	got, err := buildCellClient(cellSpec("https://s3.example.com"), stsSecret())

	require.NoError(t, err)
	require.NotNil(t, got.Issuer)
	require.NotNil(t, got.System)
	require.Equal(t, "https://s3.example.com", got.PublicS3Endpoint)
}

func TestBuildCellClient_rejectsASecretMissingAnSTSKey(t *testing.T) {
	for _, key := range []string{"sts-access-key", "sts-secret-key", "sts-role-arn"} {
		s := stsSecret()
		delete(s, key)

		_, err := buildCellClient(cellSpec("https://s3.example.com"), s)

		require.ErrorContains(t, err, key)
	}
}

func TestBuildCellClient_rejectsAPublicEndpointThatIsNotAnHTTPOrigin(t *testing.T) {
	for _, raw := range []string{"s3.example.com", "ftp://s3.example.com", "https://", "https://s3.example.com/path?x=1"} {
		_, err := buildCellClient(cellSpec(raw), stsSecret())
		require.ErrorContains(t, err, "publicS3Endpoint", raw)
	}
}
