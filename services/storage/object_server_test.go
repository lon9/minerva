package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/auditlog"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/storage"
)

type fakeObjects struct {
	calls       int
	contentType string
	content     []byte
	object      storage.Object
	err         error
}

func (f *fakeObjects) PutObject(_ context.Context, _, _, key, contentType string, content []byte) (storage.ObjectInfo, error) {
	f.calls++
	f.contentType, f.content = contentType, content
	return storage.ObjectInfo{Key: key, Size: int64(len(content))}, f.err
}

func (f *fakeObjects) GetObject(context.Context, string, string, string) (storage.Object, error) {
	f.calls++
	return f.object, f.err
}

func (f *fakeObjects) ListObjects(context.Context, string, string, string, string, int) ([]storage.ObjectInfo, string, error) {
	f.calls++
	return []storage.ObjectInfo{{Key: "a", Size: 1, UpdateTime: time.Unix(5, 0)}}, "next", f.err
}

func objectServer(authz *keyedChecker, objects *fakeObjects, opts ...storage.ServerOption) *storage.Server {
	opts = append(opts, storage.WithObjects(objects))
	return storage.NewServer(&fakeBucketOps{}, authz, opts...)
}

var (
	objectReadKeys  = []string{"storage.objects.read", "storage.data.read"}
	objectWriteKeys = []string{"storage.objects.write", "storage.data.write"}
)

func putText(text string) *storagev1.PutObjectRequest {
	return withCaller(&storagev1.PutObjectRequest{
		ProjectId: testProject, BucketName: "assets", Key: "r.md",
		Content: &storagev1.PutObjectRequest_Text{Text: text},
	})
}

func getObjectRequest() *storagev1.GetObjectRequest {
	return withCaller(&storagev1.GetObjectRequest{ProjectId: testProject, BucketName: "assets", Key: "r.md"})
}

func TestServer_Objects_needBothTheObjectAndTheDataPermission(t *testing.T) {
	for _, held := range []string{"storage.objects.write", "storage.data.write"} {
		objects := &fakeObjects{}

		_, err := objectServer(allowKeys(held), objects).PutObject(connecttest.WithRequest(t, context.Background(), putText("x")))

		require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err), "only %s", held)
		require.Zero(t, objects.calls)
	}
	for _, held := range []string{"storage.objects.read", "storage.data.read"} {
		objects := &fakeObjects{}
		s := objectServer(allowKeys(held), objects)

		_, getErr := s.GetObject(connecttest.WithRequest(t, context.Background(), getObjectRequest()))
		_, listErr := s.ListObjects(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.ListObjectsRequest{ProjectId: testProject, BucketName: "assets"})))

		require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(getErr), "only %s", held)
		require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(listErr), "only %s", held)
		require.Zero(t, objects.calls)
	}
}

func TestServer_PutObject_defaultsTheContentTypeAndAuditsWithoutContent(t *testing.T) {
	// Arrange
	objects, recorder := &fakeObjects{}, &captureRecorder{}
	s := objectServer(allowKeys(objectWriteKeys...), objects, storage.WithAuditRecorder(recorder))

	// Act
	resp, err := s.PutObject(connecttest.WithRequest(t, context.Background(), putText("secret-looking text")))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "r.md", resp.GetObject().GetKey())
	require.Equal(t, "text/plain; charset=utf-8", objects.contentType)
	require.Len(t, recorder.events, 1)
	require.Equal(t, "storage.objects.write", recorder.events[0].Action)
	require.Equal(t, "assets", recorder.events[0].ResourceID)
	require.Equal(t, auditlog.OutcomeSuccess, recorder.events[0].Outcome)
	require.Contains(t, recorder.events[0].Metadata, `"key":"r.md"`)
	require.NotContains(t, recorder.events[0].Metadata, "secret-looking")
}

func TestServer_PutObject_needsTextOrData(t *testing.T) {
	objects := &fakeObjects{}
	s := objectServer(allowKeys(objectWriteKeys...), objects)

	_, err := s.PutObject(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.PutObjectRequest{ProjectId: testProject, BucketName: "assets", Key: "r.md"})))

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Zero(t, objects.calls)
}

func TestServer_PutObject_storesDataAsOctetStreamByDefault(t *testing.T) {
	objects := &fakeObjects{}
	s := objectServer(allowKeys(objectWriteKeys...), objects)

	_, err := s.PutObject(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.PutObjectRequest{
		ProjectId: testProject, BucketName: "assets", Key: "b", Content: &storagev1.PutObjectRequest_Data{Data: []byte{0xff}},
	})))

	require.NoError(t, err)
	require.Equal(t, "application/octet-stream", objects.contentType)
	require.Equal(t, []byte{0xff}, objects.content)
}

func TestServer_GetObject_returnsUTF8AsTextAndAnythingElseAsData(t *testing.T) {
	s := objectServer(allowKeys(objectReadKeys...), &fakeObjects{object: storage.Object{Content: []byte("結果"), ContentType: "text/plain"}})
	text, err := s.GetObject(connecttest.WithRequest(t, context.Background(), getObjectRequest()))
	require.NoError(t, err)
	require.Equal(t, "結果", text.GetText())
	require.Equal(t, "text/plain", text.GetContentType())

	s = objectServer(allowKeys(objectReadKeys...), &fakeObjects{object: storage.Object{Content: []byte{0xff, 0x00}}})
	binary, err := s.GetObject(connecttest.WithRequest(t, context.Background(), getObjectRequest()))
	require.NoError(t, err)
	require.Equal(t, []byte{0xff, 0x00}, binary.GetData())
}

func TestServer_Objects_mapErrors(t *testing.T) {
	cases := map[connect.Code]error{
		connect.CodeNotFound:           storage.ErrObjectNotFound,
		connect.CodeFailedPrecondition: storage.ErrObjectTooLarge,
		connect.CodeUnavailable:        storage.ErrObjectStoreUnavailable,
	}
	for code, cause := range cases {
		s := objectServer(allowKeys(objectReadKeys...), &fakeObjects{err: cause})

		_, err := s.GetObject(connecttest.WithRequest(t, context.Background(), getObjectRequest()))

		require.Equal(t, code, connect.CodeOf(err), "%v", cause)
	}
}

func TestServer_Objects_areUnavailableWhenNotWired(t *testing.T) {
	s := storage.NewServer(&fakeBucketOps{}, allowKeys(objectReadKeys...))

	_, err := s.GetObject(connecttest.WithRequest(t, context.Background(), getObjectRequest()))

	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
}
