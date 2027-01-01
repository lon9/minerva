package seaweedfs_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/lon9/minerva/services/storage"
	"github.com/lon9/minerva/services/storage/seaweedfs"
	"github.com/lon9/minerva/services/storage/seaweedfs/seaweedfstest"
)

const (
	stsAdminAccessKey = seaweedfstest.AdminAccessKey
	stsAdminSecretKey = seaweedfstest.AdminSecretKey
	stsRoleARN        = seaweedfstest.RoleARN

	// Physical names in the exact form storage.SessionPolicy accepts.
	bucketA = "bkt-11111111-1111-1111-1111-111111111111"
	bucketB = "bkt-22222222-2222-2222-2222-222222222222"
)

// newSTSSeaweedFS starts SeaweedFS with credential-based S3 access and an STS
// role the Storage Service may assume.
func newSTSSeaweedFS(t *testing.T) string { return seaweedfstest.StartSTS(t) }

func newSTSIssuer(t *testing.T, endpoint, roleARN string) *seaweedfs.STSIssuer {
	t.Helper()
	issuer, err := seaweedfs.NewSTSIssuer(seaweedfs.STSConfig{
		Endpoint:  endpoint,
		AccessKey: stsAdminAccessKey,
		SecretKey: stsAdminSecretKey,
		RoleARN:   roleARN,
	})
	if err != nil {
		t.Fatalf("NewSTSIssuer: %v", err)
	}
	return issuer
}

func clientWith(endpoint string, c storage.Credentials) *s3.Client {
	return s3.New(s3.Options{
		BaseEndpoint: aws.String(endpoint),
		Region:       "us-east-1",
		UsePathStyle: true,
		Credentials:  credentials.NewStaticCredentialsProvider(c.AccessKeyID, c.SecretAccessKey, c.SessionToken),
	})
}

func TestNewSTSIssuer_RejectsIncompleteConfig(t *testing.T) {
	full := seaweedfs.STSConfig{Endpoint: "http://localhost:8333", AccessKey: "a", SecretKey: "s", RoleARN: stsRoleARN}
	tests := map[string]func(c *seaweedfs.STSConfig){
		"missing endpoint":   func(c *seaweedfs.STSConfig) { c.Endpoint = "" },
		"missing access key": func(c *seaweedfs.STSConfig) { c.AccessKey = "" },
		"missing secret key": func(c *seaweedfs.STSConfig) { c.SecretKey = "" },
		"missing role arn":   func(c *seaweedfs.STSConfig) { c.RoleARN = "" },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			cfg := full
			mutate(&cfg)

			// Act
			_, err := seaweedfs.NewSTSIssuer(cfg)

			// Assert
			if err == nil {
				t.Fatal("NewSTSIssuer() error = nil, want error")
			}
		})
	}
}

func TestSTSIssuer_ReturnsTemporaryCredentials(t *testing.T) {
	// Arrange
	endpoint := newSTSSeaweedFS(t)
	issuer := newSTSIssuer(t, endpoint, stsRoleARN)
	policy, err := storage.SessionPolicy(bucketA, []storage.DataAccess{storage.DataAccessRead})
	if err != nil {
		t.Fatalf("SessionPolicy: %v", err)
	}
	before := time.Now()

	// Act
	creds, err := issuer.AssumeRole(context.Background(), policy, time.Hour)

	// Assert
	if err != nil {
		t.Fatalf("AssumeRole: %v", err)
	}
	if creds.AccessKeyID == "" || creds.SecretAccessKey == "" || creds.SessionToken == "" {
		t.Fatalf("credentials incomplete: %+v", creds)
	}
	if !creds.Expiration.After(before) || creds.Expiration.After(before.Add(2*time.Hour)) {
		t.Fatalf("Expiration = %v, want within (now, now+2h]", creds.Expiration)
	}
}

func TestSTSIssuer_SessionPolicyLimitsBucketAndOperations(t *testing.T) {
	// Arrange: two buckets, each holding one object written by the admin.
	endpoint := newSTSSeaweedFS(t)
	ctx := context.Background()
	admin := clientWith(endpoint, storage.Credentials{AccessKeyID: stsAdminAccessKey, SecretAccessKey: stsAdminSecretKey})
	for _, bucket := range []string{bucketA, bucketB} {
		if _, err := admin.CreateBucket(connecttest.WithRequest(t, ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)})); err != nil {
			t.Fatalf("create %s: %v", bucket, err)
		}
		if _, err := admin.PutObject(connecttest.WithRequest(t, ctx, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String("obj"), Body: bytes.NewReader([]byte("data"))})); err != nil {
			t.Fatalf("seed %s: %v", bucket, err)
		}
	}
	issuer := newSTSIssuer(t, endpoint, stsRoleARN)

	tests := map[string]struct {
		accesses []storage.DataAccess
		act      func(c *s3.Client) error
		wantOK   bool
	}{
		"read grant can read the granted bucket": {
			accesses: []storage.DataAccess{storage.DataAccessRead},
			act: func(c *s3.Client) error {
				_, err := c.GetObject(connecttest.WithRequest(t, ctx, &s3.GetObjectInput{Bucket: aws.String(bucketA), Key: aws.String("obj")}))
				return err
			},
			wantOK: true,
		},
		"read grant cannot read another bucket": {
			accesses: []storage.DataAccess{storage.DataAccessRead},
			act: func(c *s3.Client) error {
				_, err := c.GetObject(connecttest.WithRequest(t, ctx, &s3.GetObjectInput{Bucket: aws.String(bucketB), Key: aws.String("obj")}))
				return err
			},
		},
		"read grant cannot write": {
			accesses: []storage.DataAccess{storage.DataAccessRead},
			act: func(c *s3.Client) error {
				_, err := c.PutObject(connecttest.WithRequest(t, ctx, &s3.PutObjectInput{Bucket: aws.String(bucketA), Key: aws.String("new"), Body: bytes.NewReader([]byte("x"))}))
				return err
			},
		},
		"read grant cannot delete": {
			accesses: []storage.DataAccess{storage.DataAccessRead},
			act: func(c *s3.Client) error {
				_, err := c.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(bucketA), Key: aws.String("obj")})
				return err
			},
		},
		"write grant can write the granted bucket": {
			accesses: []storage.DataAccess{storage.DataAccessWrite},
			act: func(c *s3.Client) error {
				_, err := c.PutObject(connecttest.WithRequest(t, ctx, &s3.PutObjectInput{Bucket: aws.String(bucketA), Key: aws.String("new"), Body: bytes.NewReader([]byte("x"))}))
				return err
			},
			wantOK: true,
		},
		"write grant cannot write another bucket": {
			accesses: []storage.DataAccess{storage.DataAccessWrite},
			act: func(c *s3.Client) error {
				_, err := c.PutObject(connecttest.WithRequest(t, ctx, &s3.PutObjectInput{Bucket: aws.String(bucketB), Key: aws.String("new"), Body: bytes.NewReader([]byte("x"))}))
				return err
			},
		},
		"write grant cannot delete": {
			accesses: []storage.DataAccess{storage.DataAccessWrite},
			act: func(c *s3.Client) error {
				_, err := c.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(bucketA), Key: aws.String("obj")})
				return err
			},
		},
		"delete grant can delete the granted bucket": {
			accesses: []storage.DataAccess{storage.DataAccessDelete},
			act: func(c *s3.Client) error {
				_, err := c.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(bucketA), Key: aws.String("obj")})
				return err
			},
			wantOK: true,
		},
		"scoped credentials cannot create buckets": {
			accesses: []storage.DataAccess{storage.DataAccessRead, storage.DataAccessWrite, storage.DataAccessDelete},
			act: func(c *s3.Client) error {
				_, err := c.CreateBucket(connecttest.WithRequest(t, ctx, &s3.CreateBucketInput{Bucket: aws.String("bkt-33333333-3333-3333-3333-333333333333")}))
				return err
			},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange: subtests run in random order on one container, and the
			// delete case removes the object, so restore it every time.
			if _, err := admin.PutObject(connecttest.WithRequest(t, ctx, &s3.PutObjectInput{Bucket: aws.String(bucketA), Key: aws.String("obj"), Body: bytes.NewReader([]byte("data"))})); err != nil {
				t.Fatalf("restore object: %v", err)
			}
			policy, err := storage.SessionPolicy(bucketA, tc.accesses)
			if err != nil {
				t.Fatalf("SessionPolicy: %v", err)
			}
			creds, err := issuer.AssumeRole(ctx, policy, time.Hour)
			if err != nil {
				t.Fatalf("AssumeRole: %v", err)
			}

			// Act
			err = tc.act(clientWith(endpoint, creds))

			// Assert
			if tc.wantOK && err != nil {
				t.Fatalf("operation denied, want allowed: %v", err)
			}
			if !tc.wantOK && err == nil {
				t.Fatal("operation allowed, want denied")
			}
		})
	}
}

func TestSTSIssuer_FailsForUnknownRole(t *testing.T) {
	// Arrange
	endpoint := newSTSSeaweedFS(t)
	issuer := newSTSIssuer(t, endpoint, "arn:aws:iam::role/DoesNotExist")
	policy, err := storage.SessionPolicy(bucketA, []storage.DataAccess{storage.DataAccessRead})
	if err != nil {
		t.Fatalf("SessionPolicy: %v", err)
	}

	// Act
	_, err = issuer.AssumeRole(context.Background(), policy, time.Hour)

	// Assert
	if err == nil {
		t.Fatal("AssumeRole() error = nil, want error")
	}
}

// The S3 gateway also serves STS, and it is published to browsers (ADR-0101).
// A session credential is narrowed only by its S3 session policy; if it could
// call AssumeRole again, the holder of a read-only credential would get the
// unrestricted role and every tenant's bucket. The role's trust policy must
// therefore admit only the Storage Service's own identity.
func TestSTSIssuer_SessionCredentialCannotReassumeTheRole(t *testing.T) {
	// Arrange
	endpoint := newSTSSeaweedFS(t)
	issuer := newSTSIssuer(t, endpoint, stsRoleARN)
	policy, err := storage.SessionPolicy(bucketA, []storage.DataAccess{storage.DataAccessRead})
	if err != nil {
		t.Fatalf("SessionPolicy: %v", err)
	}
	readOnly, err := issuer.AssumeRole(context.Background(), policy, time.Hour)
	if err != nil {
		t.Fatalf("AssumeRole as the Storage Service: %v", err)
	}
	holder := sts.New(sts.Options{
		BaseEndpoint: aws.String(endpoint),
		Region:       "us-east-1",
		Credentials:  credentials.NewStaticCredentialsProvider(readOnly.AccessKeyID, readOnly.SecretAccessKey, readOnly.SessionToken),
	})

	// Act
	_, err = holder.AssumeRole(context.Background(), &sts.AssumeRoleInput{
		RoleArn:         aws.String(stsRoleARN),
		RoleSessionName: aws.String("escalation"),
		DurationSeconds: aws.Int32(900),
	})

	// Assert
	if err == nil {
		t.Fatal("a read-scoped session credential re-assumed the role: it can now reach every bucket")
	}
}

// TestSTSIssuer_SessionPolicyEnforcesPrefixAndListCondition records what SeaweedFS
// does with a prefix-scoped session policy (INV-02, ADR-0118). storage.SessionPolicy
// does not build such a policy today; this pins that SeaweedFS would enforce one, so
// issuing credentials per Project prefix inside a shared system bucket is possible.
func TestSTSIssuer_SessionPolicyEnforcesPrefixAndListCondition(t *testing.T) {
	// Arrange: one bucket holding an object under each of two prefixes.
	endpoint := newSTSSeaweedFS(t)
	ctx := context.Background()
	admin := clientWith(endpoint, storage.Credentials{AccessKeyID: stsAdminAccessKey, SecretAccessKey: stsAdminSecretKey})
	if _, err := admin.CreateBucket(connecttest.WithRequest(t, ctx, &s3.CreateBucketInput{Bucket: aws.String(bucketA)})); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	for _, key := range []string{"projA/obj", "projB/obj"} {
		if _, err := admin.PutObject(connecttest.WithRequest(t, ctx, &s3.PutObjectInput{Bucket: aws.String(bucketA), Key: aws.String(key), Body: bytes.NewReader([]byte("data"))})); err != nil {
			t.Fatalf("seed %s: %v", key, err)
		}
	}
	policy := `{"Version":"2012-10-17","Statement":[
		{"Effect":"Allow","Action":["s3:GetObject","s3:PutObject","s3:DeleteObject"],"Resource":["arn:aws:s3:::` + bucketA + `/projA/*"]},
		{"Effect":"Allow","Action":["s3:ListBucket"],"Resource":["arn:aws:s3:::` + bucketA + `"],"Condition":{"StringLike":{"s3:prefix":["projA/*"]}}}]}`
	creds, err := newSTSIssuer(t, endpoint, stsRoleARN).AssumeRole(ctx, policy, time.Hour)
	if err != nil {
		t.Fatalf("AssumeRole: %v", err)
	}
	tenant := clientWith(endpoint, creds)

	tests := map[string]struct {
		act    func() error
		wantOK bool
	}{
		"reads the own prefix": {
			act: func() error {
				_, err := tenant.GetObject(connecttest.WithRequest(t, ctx, &s3.GetObjectInput{Bucket: aws.String(bucketA), Key: aws.String("projA/obj")}))
				return err
			},
			wantOK: true,
		},
		"writes the own prefix": {
			act: func() error {
				_, err := tenant.PutObject(connecttest.WithRequest(t, ctx, &s3.PutObjectInput{Bucket: aws.String(bucketA), Key: aws.String("projA/new"), Body: bytes.NewReader([]byte("x"))}))
				return err
			},
			wantOK: true,
		},
		"lists the own prefix": {
			act: func() error {
				_, err := tenant.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucketA), Prefix: aws.String("projA/")})
				return err
			},
			wantOK: true,
		},
		"cannot read another prefix": {
			act: func() error {
				_, err := tenant.GetObject(connecttest.WithRequest(t, ctx, &s3.GetObjectInput{Bucket: aws.String(bucketA), Key: aws.String("projB/obj")}))
				return err
			},
		},
		"cannot write another prefix": {
			act: func() error {
				_, err := tenant.PutObject(connecttest.WithRequest(t, ctx, &s3.PutObjectInput{Bucket: aws.String(bucketA), Key: aws.String("projB/new"), Body: bytes.NewReader([]byte("x"))}))
				return err
			},
		},
		"cannot delete in another prefix": {
			act: func() error {
				_, err := tenant.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(bucketA), Key: aws.String("projB/obj")})
				return err
			},
		},
		"cannot list another prefix": {
			act: func() error {
				_, err := tenant.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucketA), Prefix: aws.String("projB/")})
				return err
			},
		},
		"cannot list the whole bucket": {
			act: func() error {
				_, err := tenant.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucketA)})
				return err
			},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// Act
			err := tc.act()

			// Assert
			if tc.wantOK && err != nil {
				t.Fatalf("operation denied, want allowed: %v", err)
			}
			if !tc.wantOK && err == nil {
				t.Fatal("operation allowed, want denied")
			}
		})
	}
}

// TestSTSIssuer_PrefixPolicyFromStorageAdmitsHeadBucketButNotAWholeBucketList pins what the policy
// storage.SessionPolicyForPrefix builds does on SeaweedFS. The Barman Cloud plugin opens every
// operation with a HeadBucket, which carries no s3:prefix, so a policy that only allows ListBucket
// under a prefix condition leaves WAL archiving failing with Forbidden (seen on the Kind stack).
// A ListBucket statement conditioned on the key being absent admits HeadBucket, while a listing
// of the bucket (which sends an empty prefix) and of another prefix stays denied.
func TestSTSIssuer_PrefixPolicyFromStorageAdmitsHeadBucketButNotAWholeBucketList(t *testing.T) {
	// Arrange
	endpoint := newSTSSeaweedFS(t)
	ctx := context.Background()
	admin := clientWith(endpoint, storage.Credentials{AccessKeyID: stsAdminAccessKey, SecretAccessKey: stsAdminSecretKey})
	if _, err := admin.CreateBucket(connecttest.WithRequest(t, ctx, &s3.CreateBucketInput{Bucket: aws.String(bucketA)})); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	policy, err := storage.SessionPolicyForPrefix(bucketA, "projA", []storage.DataAccess{storage.DataAccessRead, storage.DataAccessWrite, storage.DataAccessDelete})
	if err != nil {
		t.Fatalf("SessionPolicyForPrefix: %v", err)
	}
	creds, err := newSTSIssuer(t, endpoint, stsRoleARN).AssumeRole(ctx, policy, time.Hour)
	if err != nil {
		t.Fatalf("AssumeRole: %v", err)
	}
	tenant := clientWith(endpoint, creds)

	tests := map[string]struct {
		act    func() error
		wantOK bool
	}{
		"HeadBucket": {act: func() error {
			_, err := tenant.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(bucketA)})
			return err
		}, wantOK: true},
		"lists the own prefix": {act: func() error {
			_, err := tenant.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucketA), Prefix: aws.String("projA/x/wals")})
			return err
		}, wantOK: true},
		"cannot list the whole bucket": {act: func() error {
			_, err := tenant.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucketA)})
			return err
		}},
		"cannot list another prefix": {act: func() error {
			_, err := tenant.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucketA), Prefix: aws.String("projB/")})
			return err
		}},
		"cannot write another prefix": {act: func() error {
			_, err := tenant.PutObject(connecttest.WithRequest(t, ctx, &s3.PutObjectInput{Bucket: aws.String(bucketA), Key: aws.String("projB/x"), Body: bytes.NewReader([]byte("x"))}))
			return err
		}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			err := tc.act()
			if tc.wantOK && err != nil {
				t.Fatalf("denied, want allowed: %v", err)
			}
			if !tc.wantOK && err == nil {
				t.Fatal("allowed, want denied")
			}
		})
	}
}
