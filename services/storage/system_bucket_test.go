package storage_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/storage"
)

func TestSystemBucketName_DerivesFromServiceAndPurpose(t *testing.T) {
	// Arrange / Act
	name, err := storage.SystemBucketName("container-registry", "blobs")

	// Assert
	require.NoError(t, err)
	require.Equal(t, "sys-container-registry-blobs", name)
}

func TestSystemBucketName_DistinctPairsNeverShareAName(t *testing.T) {
	// Arrange: pairs that would collide if purpose could contain a hyphen.
	first, err := storage.SystemBucketName("build", "logs")
	require.NoError(t, err)
	second, err := storage.SystemBucketName("build-logs", "x")
	require.NoError(t, err)

	// Assert
	require.NotEqual(t, first, second)
}

func TestSystemBucketName_RejectsAHyphenatedPurpose(t *testing.T) {
	_, err := storage.SystemBucketName("build", "logs-x")

	require.ErrorIs(t, err, storage.ErrInvalidArgument)
}

func TestSystemBucketName_RejectsMalformedInput(t *testing.T) {
	for name, tc := range map[string]struct{ service, purpose string }{
		"empty service":     {"", "blobs"},
		"empty purpose":     {"registry", ""},
		"uppercase service": {"Registry", "blobs"},
		"service path":      {"registry/x", "blobs"},
		"service wildcard":  {"reg*", "blobs"},
		"purpose wildcard":  {"registry", "bl*"},
		"purpose path":      {"registry", "a/b"},
		"purpose dot":       {"registry", "a.b"},
		"leading hyphen":    {"-registry", "blobs"},
		"trailing hyphen":   {"registry-", "blobs"},
		"too long":          {strings.Repeat("a", 60), "blobs"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := storage.SystemBucketName(tc.service, tc.purpose)
			require.ErrorIs(t, err, storage.ErrInvalidArgument)
		})
	}
}

func TestSessionPolicy_AcceptsASystemBucketAndConfinesItToThatBucket(t *testing.T) {
	// Arrange
	bucket, err := storage.SystemBucketName("audit-writer", "archive")
	require.NoError(t, err)

	// Act
	doc := buildPolicy(t, bucket, storage.DataAccessRead, storage.DataAccessWrite)

	// Assert
	for _, st := range doc.Statement {
		for _, r := range st.Resource {
			require.True(t, r == "arn:aws:s3:::"+bucket || r == "arn:aws:s3:::"+bucket+"/*", "resource %q escapes the bucket", r)
		}
	}
}

func TestSessionPolicy_RejectsSystemBucketNamesThatCouldWiden(t *testing.T) {
	for name, bucket := range map[string]string{
		"wildcard purpose": "sys-registry-*",
		"wildcard service": "sys-*-blobs",
		"slash path":       "sys-registry-blobs/other",
		"no purpose":       "sys-registry",
		"prefix only":      "sys-",
		"uppercase":        "sys-Registry-blobs",
		"trailing hyphen":  "sys-registry-blobs-",
		"too long":         "sys-" + strings.Repeat("a", 60) + "-blobs",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := storage.SessionPolicy(bucket, []storage.DataAccess{storage.DataAccessRead})
			require.ErrorIs(t, err, storage.ErrInvalidArgument)
		})
	}
}
