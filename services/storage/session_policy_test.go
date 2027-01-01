package storage_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/storage"
)

const policyBucket = "bkt-0b7f6c1e-5d2a-4c3b-9a8e-1f2d3c4b5a69"

type policyDoc struct {
	Version   string `json:"Version"`
	Statement []struct {
		Effect   string   `json:"Effect"`
		Action   []string `json:"Action"`
		Resource []string `json:"Resource"`
	} `json:"Statement"`
}

func buildPolicy(t *testing.T, bucket string, accesses ...storage.DataAccess) policyDoc {
	t.Helper()
	raw, err := storage.SessionPolicy(bucket, accesses)
	require.NoError(t, err)
	var doc policyDoc
	require.NoError(t, json.Unmarshal([]byte(raw), &doc))
	return doc
}

// allowedActions flattens every Allow statement into action -> resources.
func allowedActions(doc policyDoc) map[string][]string {
	out := map[string][]string{}
	for _, st := range doc.Statement {
		if st.Effect != "Allow" {
			continue
		}
		for _, a := range st.Action {
			out[a] = append(out[a], st.Resource...)
		}
	}
	return out
}

func TestSessionPolicy_ReadAllowsOnlyReadActionsOnThatBucket(t *testing.T) {
	doc := buildPolicy(t, policyBucket, storage.DataAccessRead)

	got := allowedActions(doc)

	require.Equal(t, "2012-10-17", doc.Version)
	require.Contains(t, got, "s3:GetObject")
	require.Contains(t, got, "s3:GetObjectVersion")
	require.Contains(t, got, "s3:ListBucket")
	require.NotContains(t, got, "s3:PutObject")
	require.NotContains(t, got, "s3:DeleteObject")
	require.NotContains(t, got, "s3:DeleteObjectVersion")
}

func TestSessionPolicy_WriteDoesNotGrantDeleteOrRead(t *testing.T) {
	got := allowedActions(buildPolicy(t, policyBucket, storage.DataAccessWrite))

	require.Contains(t, got, "s3:PutObject")
	require.NotContains(t, got, "s3:DeleteObject")
	require.NotContains(t, got, "s3:DeleteObjectVersion")
	require.NotContains(t, got, "s3:GetObject")
}

func TestSessionPolicy_DeleteIncludesVersionDeletionOnly(t *testing.T) {
	got := allowedActions(buildPolicy(t, policyBucket, storage.DataAccessDelete))

	require.Contains(t, got, "s3:DeleteObject")
	require.Contains(t, got, "s3:DeleteObjectVersion")
	require.NotContains(t, got, "s3:PutObject")
	require.NotContains(t, got, "s3:GetObject")
}

func TestSessionPolicy_EveryResourceIsConfinedToTheRequestedBucket(t *testing.T) {
	doc := buildPolicy(t, policyBucket, storage.DataAccessRead, storage.DataAccessWrite, storage.DataAccessDelete)

	for action, resources := range allowedActions(doc) {
		for _, r := range resources {
			require.Contains(t, []string{
				"arn:aws:s3:::" + policyBucket,
				"arn:aws:s3:::" + policyBucket + "/*",
			}, r, "action %s escapes the bucket", action)
		}
	}
}

func TestSessionPolicy_ListActionsTargetBucketAndObjectActionsTargetObjects(t *testing.T) {
	got := allowedActions(buildPolicy(t, policyBucket, storage.DataAccessRead))

	require.Equal(t, []string{"arn:aws:s3:::" + policyBucket}, got["s3:ListBucket"])
	require.Equal(t, []string{"arn:aws:s3:::" + policyBucket + "/*"}, got["s3:GetObject"])
}

func TestSessionPolicy_DuplicateAccessesDoNotDuplicateActions(t *testing.T) {
	once := buildPolicy(t, policyBucket, storage.DataAccessRead)
	twice := buildPolicy(t, policyBucket, storage.DataAccessRead, storage.DataAccessRead)

	require.Equal(t, allowedActions(once), allowedActions(twice))
}

func TestSessionPolicy_RejectsEmptyOrUnknownAccess(t *testing.T) {
	_, err := storage.SessionPolicy(policyBucket, nil)
	require.ErrorIs(t, err, storage.ErrInvalidArgument)

	_, err = storage.SessionPolicy(policyBucket, []storage.DataAccess{"admin"})
	require.ErrorIs(t, err, storage.ErrInvalidArgument)
}

func TestSessionPolicy_RejectsBucketNamesThatCouldWiden(t *testing.T) {
	for name, bucket := range map[string]string{
		"empty":           "",
		"wildcard":        "*",
		"prefix wildcard": "bkt-*",
		"slash path":      policyBucket + "/other",
		"not a bkt uid":   "tenant-bucket",
		"uppercase uid":   "bkt-0B7F6C1E-5D2A-4C3B-9A8E-1F2D3C4B5A69",
		"trailing junk":   policyBucket + "x",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := storage.SessionPolicy(bucket, []storage.DataAccess{storage.DataAccessRead})
			require.ErrorIs(t, err, storage.ErrInvalidArgument)
		})
	}
}

const (
	projectPrefix = "0b7f6c1e-5d2a-4c3b-9a8e-1f2d3c4b5a69"
	otherPrefix   = "9c1d2e3f-4a5b-4c6d-8e7f-0a1b2c3d4e5f"
)

type prefixedPolicyDoc struct {
	Statement []struct {
		Effect    string                    `json:"Effect"`
		Action    []string                  `json:"Action"`
		Resource  []string                  `json:"Resource"`
		Condition map[string]map[string]any `json:"Condition"`
	} `json:"Statement"`
}

func buildPrefixedPolicy(t *testing.T, prefix string, accesses ...storage.DataAccess) prefixedPolicyDoc {
	t.Helper()
	raw, err := storage.SessionPolicyForPrefix(policyBucket, prefix, accesses)
	require.NoError(t, err)
	var doc prefixedPolicyDoc
	require.NoError(t, json.Unmarshal([]byte(raw), &doc))
	return doc
}

func TestSessionPolicyForPrefix_ObjectActionsAreConfinedToThePrefix(t *testing.T) {
	doc := buildPrefixedPolicy(t, projectPrefix, storage.DataAccessRead, storage.DataAccessWrite, storage.DataAccessDelete)

	for _, st := range doc.Statement {
		for _, r := range st.Resource {
			if r == "arn:aws:s3:::"+policyBucket {
				continue // the bucket ARN itself, only reachable with a prefix condition below
			}
			require.Equal(t, "arn:aws:s3:::"+policyBucket+"/"+projectPrefix+"/*", r)
		}
	}
}

func TestSessionPolicyForPrefix_OnlyAnAbsentPrefixIsAdmittedForTheBucketProbe(t *testing.T) {
	doc := buildPrefixedPolicy(t, projectPrefix, storage.DataAccessWrite)

	var probes int
	for _, st := range doc.Statement {
		if _, ok := st.Condition["Null"]; !ok {
			continue
		}
		probes++
		require.Equal(t, []string{"s3:ListBucket"}, st.Action,
			"the Barman plugin's HeadBucket needs this and nothing else at bucket level")
		require.Equal(t, "true", st.Condition["Null"]["s3:prefix"], "a plain string, not an array")
	}
	require.Equal(t, 1, probes)
}

func TestSessionPolicyForPrefix_ListingIsConditionedOnThePrefix(t *testing.T) {
	doc := buildPrefixedPolicy(t, projectPrefix, storage.DataAccessRead, storage.DataAccessWrite)

	var bucketStatements int
	for _, st := range doc.Statement {
		for _, r := range st.Resource {
			if r != "arn:aws:s3:::"+policyBucket {
				continue
			}
			if _, probe := st.Condition["Null"]; probe {
				continue // the HeadBucket statement, checked by its own test
			}
			bucketStatements++
			require.Equal(t, []any{projectPrefix + "/*"}, st.Condition["StringLike"]["s3:prefix"],
				"a bucket-level action without the prefix condition would list every Project's backups")
		}
	}
	require.Positive(t, bucketStatements)
}

func TestSessionPolicyForPrefix_NeverNamesAnotherPrefix(t *testing.T) {
	raw, err := storage.SessionPolicyForPrefix(policyBucket, projectPrefix, []storage.DataAccess{storage.DataAccessRead})
	require.NoError(t, err)
	require.NotContains(t, raw, otherPrefix)
}

func TestSessionPolicyForPrefix_RejectsPrefixesThatCouldWiden(t *testing.T) {
	for _, prefix := range []string{"", "*", "a/*", "a?", "../x", "a/../b", "/abs", "a//b", "a b", "a\"b"} {
		_, err := storage.SessionPolicyForPrefix(policyBucket, prefix, []storage.DataAccess{storage.DataAccessRead})
		require.Error(t, err, "prefix %q", prefix)
	}
}

func TestSessionPolicy_WithoutAPrefixStillCoversTheWholeBucket(t *testing.T) {
	doc := buildPolicy(t, policyBucket, storage.DataAccessRead)
	require.Contains(t, allowedActions(doc)["s3:GetObject"], "arn:aws:s3:::"+policyBucket+"/*")
}

func TestSessionPolicy_OnlyWriteMaySendAnACLAndOnlyThePrivateOne(t *testing.T) {
	doc := buildPrefixedPolicy(t, projectPrefix, storage.DataAccessRead, storage.DataAccessWrite, storage.DataAccessDelete)

	found := 0
	for _, st := range doc.Statement {
		for _, action := range st.Action {
			if action != "s3:PutObjectAcl" {
				continue
			}
			found++
			require.Equal(t, []string{"s3:PutObjectAcl"}, st.Action, "the condition must not narrow other actions")
			require.Equal(t, "private", st.Condition["StringEquals"]["s3:x-amz-acl"])
		}
	}
	require.Equal(t, 1, found)
	require.NotContains(t, allowedActions(buildPolicy(t, policyBucket, storage.DataAccessRead, storage.DataAccessDelete)), "s3:PutObjectAcl")
}
