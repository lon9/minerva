package seaweedfs_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/storage"
	"github.com/lon9/minerva/services/storage/seaweedfs"
)

const (
	objectBucket = "bkt-aaaaaaaa-1111-2222-3333-444444444444"
	otherBucket  = "bkt-bbbbbbbb-1111-2222-3333-444444444444"
)

func TestObjectStore_readsAndWritesWithSessionCredentialsOnly(t *testing.T) {
	// Arrange
	ctx := context.Background()
	endpoint := newSTSSeaweedFS(t)
	admin := clientWith(endpoint, storage.Credentials{AccessKeyID: stsAdminAccessKey, SecretAccessKey: stsAdminSecretKey})
	for _, b := range []string{objectBucket, otherBucket} {
		_, err := admin.CreateBucket(connecttest.WithRequest(t, ctx, &s3.CreateBucketInput{Bucket: aws.String(b)}))
		require.NoError(t, err)
	}
	backend, err := seaweedfs.NewS3Backend(seaweedfs.Config{Endpoint: endpoint, AccessKey: stsAdminAccessKey, SecretKey: stsAdminSecretKey})
	require.NoError(t, err)
	require.NoError(t, backend.EnableVersioning(ctx, objectBucket))
	store := seaweedfs.NewObjectStore(endpoint)
	issuer := newSTSIssuer(t, endpoint, stsRoleARN)
	credsFor := func(accesses ...storage.DataAccess) storage.Credentials {
		policy, err := storage.SessionPolicy(objectBucket, accesses)
		require.NoError(t, err)
		creds, err := issuer.AssumeRole(ctx, policy, storage.ObjectCredentialLifetime)
		require.NoError(t, err)
		creds.PhysicalBucket = objectBucket
		return creds
	}
	read, write := credsFor(storage.DataAccessRead), credsFor(storage.DataAccessWrite)

	t.Run("round trip, overwrite and keys that look like filer paths", func(t *testing.T) {
		// Keys with a parent/child relation and SeaweedFS's own directory names.
		for _, key := range []string{"reports/result.md", "a", "a/b", "x.versions", "x", "日本語 key?#%.txt"} {
			require.NoError(t, store.PutObject(ctx, write, key, "text/plain", []byte("first "+key)), key)
			require.NoError(t, store.PutObject(ctx, write, key, "text/markdown", []byte("v2 "+key)), key)

			got, err := store.GetObject(ctx, read, key, storage.MaxObjectBytes)

			require.NoError(t, err, key)
			require.Equal(t, "v2 "+key, string(got.Content), key)
			require.Equal(t, "text/markdown", got.ContentType, key)
			require.EqualValues(t, len(got.Content), got.Size, key)
			require.False(t, got.UpdateTime.IsZero(), key)
		}
	})

	t.Run("later writes leave the earlier keys alone and the listing shows only keys", func(t *testing.T) {
		// Both orders of a parent/child pair: "a" was written before "a/b" above.
		for _, key := range []string{"c/d", "c", "w.versions", "w", "z.uploads/q", "m/.versions", ".uploads"} {
			require.NoError(t, store.PutObject(ctx, write, key, "text/markdown", []byte("v2 "+key)), key)
		}
		want := []string{"z.uploads/q", "m/.versions", ".uploads", "a", "a/b", "c", "c/d", "reports/result.md", "w", "w.versions", "x", "x.versions", "日本語 key?#%.txt"}
		for _, key := range want {
			got, err := store.GetObject(ctx, read, key, storage.MaxObjectBytes)
			require.NoError(t, err, key)
			require.Equal(t, "v2 "+key, string(got.Content), key)
		}
		for _, pageSize := range []int{1, 2, 1000} {
			var keys []string
			token := ""
			for pages := 0; pages < 3*len(want); pages++ {
				page, next, err := store.ListObjects(ctx, read, "", token, pageSize)
				require.NoError(t, err)
				for _, o := range page {
					keys = append(keys, o.Key)
				}
				if token = next; token == "" {
					break
				}
			}
			require.ElementsMatch(t, want, keys, "page size %d", pageSize)
		}
	})

	t.Run("list pages by prefix", func(t *testing.T) {
		for _, key := range []string{"p/1", "p/2", "p/3"} {
			require.NoError(t, store.PutObject(ctx, write, key, "text/plain", []byte("x")))
		}
		var keys []string
		token := ""
		for {
			page, next, err := store.ListObjects(ctx, read, "p/", token, 2)
			require.NoError(t, err)
			require.LessOrEqual(t, len(page), 2)
			for _, o := range page {
				keys = append(keys, o.Key)
			}
			if next == "" {
				break
			}
			token = next
		}
		require.Equal(t, []string{"p/1", "p/2", "p/3"}, keys)
	})

	t.Run("missing and oversized objects", func(t *testing.T) {
		_, err := store.GetObject(ctx, read, "nope", storage.MaxObjectBytes)
		require.ErrorIs(t, err, storage.ErrObjectNotFound)

		require.NoError(t, store.PutObject(ctx, write, "five", "text/plain", []byte("12345")))
		_, err = store.GetObject(ctx, read, "five", 4)
		require.ErrorIs(t, err, storage.ErrObjectTooLarge)
		got, err := store.GetObject(ctx, read, "five", 5)
		require.NoError(t, err)
		require.Equal(t, "12345", string(got.Content))
	})

	t.Run("the credentials decide", func(t *testing.T) {
		require.Error(t, store.PutObject(ctx, read, "denied", "text/plain", []byte("x")))
		_, err := store.GetObject(ctx, write, "five", 100)
		require.Error(t, err)
		require.NotErrorIs(t, err, storage.ErrObjectNotFound)

		elsewhere := read
		elsewhere.PhysicalBucket = otherBucket
		_, _, err = store.ListObjects(ctx, elsewhere, "", "", 10)
		require.Error(t, err)
	})
}
