package storage_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/storage"
)

type fakeObjectStore struct {
	calls       int
	creds       storage.Credentials
	key         string
	contentType string
	content     []byte
	prefix      string
	token       string
	limit       int
	maxBytes    int64
	object      storage.Object
	err         error
}

func (f *fakeObjectStore) PutObject(_ context.Context, creds storage.Credentials, key, contentType string, content []byte) error {
	f.calls++
	f.creds, f.key, f.contentType, f.content = creds, key, contentType, content
	return f.err
}

func (f *fakeObjectStore) GetObject(_ context.Context, creds storage.Credentials, key string, maxBytes int64) (storage.Object, error) {
	f.calls++
	f.creds, f.key, f.maxBytes = creds, key, maxBytes
	return f.object, f.err
}

func (f *fakeObjectStore) ListObjects(_ context.Context, creds storage.Credentials, prefix, token string, limit int) ([]storage.ObjectInfo, string, error) {
	f.calls++
	f.creds, f.prefix, f.token, f.limit = creds, prefix, token, limit
	return []storage.ObjectInfo{f.object.ObjectInfo}, "next", f.err
}

func newObjectService(t *testing.T, issuer *fakeIssuer, store *fakeObjectStore) *storage.Service {
	t.Helper()
	return storage.NewService(newClient(t, readyBucket("assets", testProject)),
		storage.WithCells(staticCells{storage.CellClient{Issuer: issuer, Objects: store}}),
		storage.WithClock(func() time.Time { return time.Unix(1000, 0) }))
}

func TestPutObject_writesWithCredentialsThatOnlyAllowWritingThatBucket(t *testing.T) {
	// Arrange
	issuer, store := &fakeIssuer{}, &fakeObjectStore{}
	svc := newObjectService(t, issuer, store)

	// Act
	info, err := svc.PutObject(context.Background(), testProject, "assets", "reports/result.md", "text/plain", []byte("ok"))

	// Assert
	require.NoError(t, err)
	require.Equal(t, storage.ObjectInfo{Key: "reports/result.md", Size: 2, UpdateTime: time.Unix(1000, 0)}, info)
	require.Equal(t, testPhysicalName, store.creds.PhysicalBucket)
	require.Equal(t, []byte("ok"), store.content)
	require.Contains(t, issuer.policy, "s3:PutObject")
	require.NotContains(t, issuer.policy, "s3:GetObject")
	require.NotContains(t, issuer.policy, "s3:DeleteObject")
	require.Equal(t, storage.ObjectCredentialLifetime, issuer.duration)
}

func TestGetObject_andListObjects_useReadOnlyCredentials(t *testing.T) {
	// Arrange
	issuer, store := &fakeIssuer{}, &fakeObjectStore{}
	svc := newObjectService(t, issuer, store)

	// Act
	_, err := svc.GetObject(context.Background(), testProject, "assets", "a.txt")
	require.NoError(t, err)
	require.NotContains(t, issuer.policy, "s3:PutObject")
	require.EqualValues(t, storage.MaxObjectBytes, store.maxBytes)

	_, next, err := svc.ListObjects(context.Background(), testProject, "assets", "reports/", "tok", 0)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "next", next)
	require.Equal(t, "reports/", store.prefix)
	require.Equal(t, "tok", store.token)
	require.Equal(t, 100, store.limit)
	require.NotContains(t, issuer.policy, "s3:PutObject")
}

func TestListObjects_capsThePageSize(t *testing.T) {
	store := &fakeObjectStore{}
	svc := newObjectService(t, &fakeIssuer{}, store)

	_, _, err := svc.ListObjects(context.Background(), testProject, "assets", "", "", 5000)

	require.NoError(t, err)
	require.Equal(t, 1000, store.limit)
}

func TestObjects_refuseUnsafeKeysBeforeIssuingCredentials(t *testing.T) {
	keys := map[string]string{
		"empty": "", "leading slash": "/a", "trailing slash": "a/", "empty segment": "a//b",
		"dot segment": "a/./b", "dot dot segment": "a/../b", "only dot dot": "..",
		"newline": "a\nb", "under .uploads": ".uploads/y", "under a nested .uploads": "a/.uploads/y",
		"under .versions": ".versions/y", "under a version directory": "a.versions/v_1", "too long": strings.Repeat("k", 1025), "invalid utf8": "a\xff",
	}
	for name, key := range keys {
		t.Run(name, func(t *testing.T) {
			// Arrange
			issuer, store := &fakeIssuer{}, &fakeObjectStore{}
			svc := newObjectService(t, issuer, store)

			// Act
			_, putErr := svc.PutObject(context.Background(), testProject, "assets", key, "text/plain", []byte("x"))
			_, getErr := svc.GetObject(context.Background(), testProject, "assets", key)

			// Assert
			require.ErrorIs(t, putErr, storage.ErrInvalidArgument)
			require.ErrorIs(t, getErr, storage.ErrInvalidArgument)
			require.Zero(t, issuer.calls)
			require.Zero(t, store.calls)
		})
	}
}

// Only as a directory is one of these names SeaweedFS's own.
func TestObjects_acceptSeaweedFSsNamesAsTheLastSegment(t *testing.T) {
	for _, key := range []string{".uploads", "a/.versions", "report.versions", "z.uploads/q", ".hidden/q"} {
		store := &fakeObjectStore{}
		svc := newObjectService(t, &fakeIssuer{}, store)

		_, err := svc.PutObject(context.Background(), testProject, "assets", key, "text/plain", []byte("x"))

		require.NoError(t, err, "key %q", key)
	}
}

func TestListObjects_refusesUnsafePrefixes(t *testing.T) {
	for _, prefix := range []string{"/a", "a/../", "../", "a\x00", strings.Repeat("p", 1025)} {
		store := &fakeObjectStore{}
		svc := newObjectService(t, &fakeIssuer{}, store)

		_, _, err := svc.ListObjects(context.Background(), testProject, "assets", prefix, "", 0)

		require.ErrorIs(t, err, storage.ErrInvalidArgument, "prefix %q", prefix)
		require.Zero(t, store.calls)
	}
}

func TestPutObject_refusesContentOverTheLimit(t *testing.T) {
	store := &fakeObjectStore{}
	svc := newObjectService(t, &fakeIssuer{}, store)

	_, err := svc.PutObject(context.Background(), testProject, "assets", "big", "text/plain", make([]byte, storage.MaxObjectBytes+1))

	require.ErrorIs(t, err, storage.ErrInvalidArgument)
	require.Zero(t, store.calls)
}

func TestObjects_doNotReachAnotherProjectsBucket(t *testing.T) {
	issuer, store := &fakeIssuer{}, &fakeObjectStore{}
	svc := storage.NewService(newClient(t, readyBucket("assets", "p-other")),
		storage.WithCells(staticCells{storage.CellClient{Issuer: issuer, Objects: store}}))

	_, err := svc.GetObject(context.Background(), testProject, "assets", "a.txt")

	require.ErrorIs(t, err, storage.ErrBucketNotFound)
	require.Zero(t, issuer.calls)
	require.Zero(t, store.calls)
}

func TestObjects_keepTheStoresAnswersAndHideItsFailures(t *testing.T) {
	cases := map[string]struct{ err, want error }{
		"missing key": {storage.ErrObjectNotFound, storage.ErrObjectNotFound},
		"too large":   {storage.ErrObjectTooLarge, storage.ErrObjectTooLarge},
		"other":       {errors.New("dial tcp: refused"), storage.ErrObjectStoreUnavailable},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			svc := newObjectService(t, &fakeIssuer{}, &fakeObjectStore{err: tc.err})

			_, err := svc.GetObject(context.Background(), testProject, "assets", "a.txt")

			require.ErrorIs(t, err, tc.want)
		})
	}
}

func TestObjects_areUnavailableWhenTheCellHasNoObjectStore(t *testing.T) {
	svc := newCredentialService(t, &fakeIssuer{}, readyBucket("assets", testProject))

	_, err := svc.GetObject(context.Background(), testProject, "assets", "a.txt")

	require.ErrorIs(t, err, storage.ErrObjectStoreUnavailable)
}
