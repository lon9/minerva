package seaweedfs_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/lon9/minerva/pkg/connecttest"
	"github.com/lon9/minerva/services/storage"
	"github.com/lon9/minerva/services/storage/seaweedfs"
)

const allUsersGrant = `uri="http://acs.amazonaws.com/groups/global/AllUsers"`

// SeaweedFS 4.49 and later ask for s3:PutObjectAcl on every upload that carries an ACL. zot's S3
// driver sends "private" on all of them and cannot be told not to, so without it no image can be
// pushed. The same permission could publish an object, which a credential must never do.
func TestSTSIssuer_WriteCredentialMaySendThePrivateACLButNeverPublish(t *testing.T) {
	// Arrange
	endpoint := newSTSSeaweedFS(t)
	ctx := context.Background()
	admin := clientWith(endpoint, storage.Credentials{AccessKeyID: stsAdminAccessKey, SecretAccessKey: stsAdminSecretKey})
	backend, err := seaweedfs.NewS3Backend(seaweedfs.Config{Endpoint: endpoint, AccessKey: stsAdminAccessKey, SecretKey: stsAdminSecretKey})
	if err != nil {
		t.Fatalf("NewS3Backend: %v", err)
	}
	if err := backend.EnsureBucket(ctx, bucketA); err != nil {
		t.Fatalf("EnsureBucket: %v", err)
	}
	for _, key := range []string{"p/seed", "seed"} {
		if _, err := admin.PutObject(connecttest.WithRequest(t, ctx, &s3.PutObjectInput{Bucket: aws.String(bucketA), Key: aws.String(key), Body: bytes.NewReader([]byte("data"))})); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	issuer := newSTSIssuer(t, endpoint, stsRoleARN)
	accesses := []storage.DataAccess{storage.DataAccessRead, storage.DataAccessWrite}
	whole, err := storage.SessionPolicy(bucketA, accesses)
	if err != nil {
		t.Fatal(err)
	}
	prefixed, err := storage.SessionPolicyForPrefix(bucketA, "p", accesses)
	if err != nil {
		t.Fatal(err)
	}

	put := func(edit func(*s3.PutObjectInput)) func(*s3.Client) error {
		return func(c *s3.Client) error {
			in := &s3.PutObjectInput{Bucket: aws.String(bucketA), Key: aws.String("p/new"), Body: bytes.NewReader([]byte("x"))}
			edit(in)
			_, err := c.PutObject(connecttest.WithRequest(t, ctx, in))
			return err
		}
	}
	putACL := func(edit func(*s3.PutObjectAclInput)) func(*s3.Client) error {
		return func(c *s3.Client) error {
			in := &s3.PutObjectAclInput{Bucket: aws.String(bucketA), Key: aws.String("p/seed")}
			edit(in)
			_, err := c.PutObjectAcl(connecttest.WithRequest(t, ctx, in))
			return err
		}
	}
	tests := map[string]struct {
		act    func(*s3.Client) error
		wantOK bool
	}{
		"upload without an ACL": {act: put(func(*s3.PutObjectInput) {}), wantOK: true},
		"upload with the private ACL": {act: put(func(in *s3.PutObjectInput) {
			in.ACL = types.ObjectCannedACLPrivate
		}), wantOK: true},
		"copy with the private ACL": {act: func(c *s3.Client) error {
			_, err := c.CopyObject(connecttest.WithRequest(t, ctx, &s3.CopyObjectInput{
				Bucket: aws.String(bucketA), Key: aws.String("p/copy"), CopySource: aws.String(bucketA + "/p/seed"), ACL: types.ObjectCannedACLPrivate,
			}))
			return err
		}, wantOK: true},
		"multipart upload with the private ACL": {act: func(c *s3.Client) error {
			_, err := c.CreateMultipartUpload(connecttest.WithRequest(t, ctx, &s3.CreateMultipartUploadInput{
				Bucket: aws.String(bucketA), Key: aws.String("p/multi"), ACL: types.ObjectCannedACLPrivate,
			}))
			return err
		}, wantOK: true},
		"copy with the public-read ACL": {act: func(c *s3.Client) error {
			_, err := c.CopyObject(connecttest.WithRequest(t, ctx, &s3.CopyObjectInput{
				Bucket: aws.String(bucketA), Key: aws.String("p/new"), CopySource: aws.String(bucketA + "/p/seed"), ACL: types.ObjectCannedACLPublicRead,
			}))
			return err
		}},
		"upload with the public-read ACL": {act: put(func(in *s3.PutObjectInput) {
			in.ACL = types.ObjectCannedACLPublicRead
		})},
		"upload that grants everyone read": {act: put(func(in *s3.PutObjectInput) {
			in.GrantRead = aws.String(allUsersGrant)
		})},
		"upload with the private ACL that also grants everyone read": {act: put(func(in *s3.PutObjectInput) {
			in.ACL = types.ObjectCannedACLPrivate
			in.GrantRead = aws.String(allUsersGrant)
		})},
		"publishing an existing object": {act: putACL(func(in *s3.PutObjectAclInput) {
			in.ACL = types.ObjectCannedACLPublicRead
		})},
		"granting everyone read on an existing object": {act: putACL(func(in *s3.PutObjectAclInput) {
			in.GrantRead = aws.String(allUsersGrant)
		})},
		"private ACL whose body grants everyone read": {act: putACL(func(in *s3.PutObjectAclInput) {
			in.ACL = types.ObjectCannedACLPrivate
			in.AccessControlPolicy = &types.AccessControlPolicy{
				Owner: &types.Owner{ID: aws.String("admin")},
				Grants: []types.Grant{{
					Grantee:    &types.Grantee{Type: types.TypeGroup, URI: aws.String("http://acs.amazonaws.com/groups/global/AllUsers")},
					Permission: types.PermissionRead,
				}},
			}
		})},
	}
	for scope, policy := range map[string]string{"whole bucket": whole, "prefix": prefixed} {
		creds, err := issuer.AssumeRole(ctx, policy, time.Hour)
		if err != nil {
			t.Fatalf("AssumeRole: %v", err)
		}
		for name, tc := range tests {
			t.Run(scope+"/"+name, func(t *testing.T) {
				// Act
				err := tc.act(clientWith(endpoint, creds))

				// Assert
				if tc.wantOK && err != nil {
					t.Fatalf("want success, got %v", err)
				}
				if !tc.wantOK && err == nil {
					anonymous := s3.New(s3.Options{BaseEndpoint: aws.String(endpoint), Region: "us-east-1", UsePathStyle: true})
					_, seed := anonymous.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucketA), Key: aws.String("p/seed")})
					_, fresh := anonymous.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucketA), Key: aws.String("p/new")})
					t.Fatalf("want the request refused; readable by anyone now: existing=%v new=%v", seed == nil, fresh == nil)
				}
			})
		}
	}

	// SeaweedFS starts a multipart upload without asking for s3:PutObjectAcl, so what counts is
	// whether anyone can read the finished object.
	t.Run("a multipart upload with the public-read ACL stays unreadable", func(t *testing.T) {
		creds, err := issuer.AssumeRole(ctx, whole, time.Hour)
		if err != nil {
			t.Fatalf("AssumeRole: %v", err)
		}
		c, bucket, key := clientWith(endpoint, creds), aws.String(bucketA), aws.String("p/multi-public")

		// Act
		up, err := c.CreateMultipartUpload(connecttest.WithRequest(t, ctx, &s3.CreateMultipartUploadInput{Bucket: bucket, Key: key, ACL: types.ObjectCannedACLPublicRead}))
		if err != nil {
			return // refused outright: nothing was published
		}
		part, err := c.UploadPart(connecttest.WithRequest(t, ctx, &s3.UploadPartInput{Bucket: bucket, Key: key, UploadId: up.UploadId, PartNumber: aws.Int32(1), Body: bytes.NewReader([]byte("x"))}))
		if err != nil {
			t.Fatalf("UploadPart: %v", err)
		}
		_, err = c.CompleteMultipartUpload(connecttest.WithRequest(t, ctx, &s3.CompleteMultipartUploadInput{Bucket: bucket, Key: key, UploadId: up.UploadId,
			MultipartUpload: &types.CompletedMultipartUpload{Parts: []types.CompletedPart{{ETag: part.ETag, PartNumber: aws.Int32(1)}}}}))
		if err != nil {
			t.Fatalf("CompleteMultipartUpload: %v", err)
		}

		// Assert
		anonymous := s3.New(s3.Options{BaseEndpoint: aws.String(endpoint), Region: "us-east-1", UsePathStyle: true})
		if _, err := anonymous.GetObject(connecttest.WithRequest(t, ctx, &s3.GetObjectInput{Bucket: bucket, Key: key})); err == nil {
			t.Fatal("anyone can read the object")
		}
	})
}
