package storage

import (
	"encoding/json"
	"regexp"
	"strings"
)

// DataAccess is one data-plane capability a credential may carry. Each maps to
// its own permission key (storage.data.read/write/delete): delete and
// overwrite are never implied by write (ADR-0051 Decision 3).
type DataAccess string

const (
	DataAccessRead   DataAccess = "read"
	DataAccessWrite  DataAccess = "write"
	DataAccessDelete DataAccess = "delete"
)

// PermissionKey is the permission_key the caller must hold for this access.
func (a DataAccess) PermissionKey() (string, bool) {
	switch a {
	case DataAccessRead:
		return PermissionDataRead, true
	case DataAccessWrite:
		return PermissionDataWrite, true
	case DataAccessDelete:
		return PermissionDataDelete, true
	}
	return "", false
}

const sessionPolicyVersion = "2012-10-17"

// physicalBucketPattern is exactly what physicalName produces ("bkt-" + a
// lower-case UID). Anything else (wildcards, paths, other names) is refused so
// a bucket name can never widen the policy's resource ARNs.
var physicalBucketPattern = regexp.MustCompile(`^bkt-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// accessActions: bucketLevel actions apply to the bucket ARN, objectLevel to
// the objects under it.
var accessActions = map[DataAccess]struct{ bucketLevel, objectLevel []string }{
	DataAccessRead: {
		bucketLevel: []string{"s3:ListBucket", "s3:ListBucketVersions"},
		objectLevel: []string{"s3:GetObject", "s3:GetObjectVersion"},
	},
	DataAccessWrite: {
		bucketLevel: []string{"s3:ListBucketMultipartUploads"},
		objectLevel: []string{"s3:PutObject", "s3:AbortMultipartUpload", "s3:ListMultipartUploadParts"},
	},
	DataAccessDelete: {
		objectLevel: []string{"s3:DeleteObject", "s3:DeleteObjectVersion"},
	},
}

// privateACL is the only ACL a write credential may send. SeaweedFS asks for s3:PutObjectAcl on
// every upload that carries one, and some clients (zot's S3 driver) always send "private". Any
// other value could publish the object to everyone, past every check of this service.
const privateACL = "private"

type policyStatement struct {
	Effect    string                    `json:"Effect"`
	Action    []string                  `json:"Action"`
	Resource  []string                  `json:"Resource"`
	Condition map[string]map[string]any `json:"Condition,omitempty"`
}

// prefixPattern is what a credential's prefix may be: one or more "/"-separated
// segments of letters, digits, "." "_" "-". No wildcard, no empty segment, no
// leading or trailing "/" and no "." / ".." segment, so a prefix can never widen
// the policy's resource ARNs or its s3:prefix condition.
var prefixPattern = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*$`)

// SessionPolicy builds the inline session policy passed to STS AssumeRole. It
// allows only the requested accesses, only on the one physical bucket: this is
// the tenant-isolation boundary of GetStorageCredentials (ADR-0066).
func SessionPolicy(physicalBucket string, accesses []DataAccess) (string, error) {
	return sessionPolicy(physicalBucket, "", accesses)
}

// SessionPolicyForPrefix is SessionPolicy confined to the keys under prefix: the
// object actions apply only to <prefix>/*, and the bucket-level actions (listing)
// only to requests that name that prefix. SeaweedFS's STS enforces both (verified
// in TestSTSIssuer_SessionPolicyEnforcesPrefixAndListCondition). The prefix is
// required here; use SessionPolicy for a whole-bucket credential.
func SessionPolicyForPrefix(physicalBucket, prefix string, accesses []DataAccess) (string, error) {
	if !prefixPattern.MatchString(prefix) || strings.Contains(prefix, "..") {
		return "", invalidArgument("invalid prefix")
	}
	return sessionPolicy(physicalBucket, prefix, accesses)
}

func sessionPolicy(physicalBucket, prefix string, accesses []DataAccess) (string, error) {
	if !physicalBucketPattern.MatchString(physicalBucket) && !isSystemBucketName(physicalBucket) {
		return "", invalidArgument("invalid physical bucket name")
	}
	if len(accesses) == 0 {
		return "", invalidArgument("at least one access is required")
	}
	var bucketActions, objectActions []string
	seen := map[DataAccess]bool{}
	for _, a := range accesses {
		actions, ok := accessActions[a]
		if !ok {
			return "", invalidArgument("unknown access %q", a)
		}
		if seen[a] {
			continue
		}
		seen[a] = true
		bucketActions = append(bucketActions, actions.bucketLevel...)
		objectActions = append(objectActions, actions.objectLevel...)
	}
	bucketARN := "arn:aws:s3:::" + physicalBucket
	objectsARN := bucketARN + "/*"
	var bucketCondition map[string]map[string]any
	if prefix != "" {
		objectsARN = bucketARN + "/" + prefix + "/*"
		bucketCondition = map[string]map[string]any{"StringLike": {"s3:prefix": []string{prefix + "/*"}}}
	}
	var statements []policyStatement
	if len(bucketActions) > 0 {
		statements = append(statements, policyStatement{Effect: "Allow", Action: bucketActions, Resource: []string{bucketARN}, Condition: bucketCondition})
	}
	if prefix != "" {
		// HeadBucket, which the Barman Cloud plugin sends before any other request, carries no
		// s3:prefix and would be refused by the StringLike condition above. Admitting ListBucket
		// when the key is absent lets it through; a listing always sends the key, so it still has
		// to match the prefix. The Null value is a plain string: SeaweedFS reads the array form as
		// matching a listing of any prefix too. Checked against SeaweedFS in TestSTSIssuer_PrefixPolicyFromStorage...
		statements = append(statements, policyStatement{
			Effect: "Allow", Action: []string{"s3:ListBucket"}, Resource: []string{bucketARN},
			Condition: map[string]map[string]any{"Null": {"s3:prefix": "true"}},
		})
	}
	if len(objectActions) > 0 {
		statements = append(statements, policyStatement{Effect: "Allow", Action: objectActions, Resource: []string{objectsARN}})
	}
	if seen[DataAccessWrite] {
		statements = append(statements, policyStatement{
			Effect: "Allow", Action: []string{"s3:PutObjectAcl"}, Resource: []string{objectsARN},
			Condition: map[string]map[string]any{"StringEquals": {"s3:x-amz-acl": privateACL}},
		})
	}
	raw, err := json.Marshal(struct {
		Version   string            `json:"Version"`
		Statement []policyStatement `json:"Statement"`
	}{sessionPolicyVersion, statements})
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
