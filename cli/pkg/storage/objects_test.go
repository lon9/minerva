package storage_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

type fakeObjectServer struct {
	fakeStorageServer
	put    *storagev1.PutObjectRequest
	get    *storagev1.GetObjectRequest
	listed *storagev1.ListObjectsRequest
}

func (f *fakeObjectServer) PutObject(_ context.Context, req *storagev1.PutObjectRequest) (*storagev1.PutObjectResponse, error) {
	f.put = req
	return &storagev1.PutObjectResponse{Object: &storagev1.ObjectInfo{Key: req.Key, Size: int64(len(req.GetData()))}}, nil
}

func (f *fakeObjectServer) GetObject(_ context.Context, req *storagev1.GetObjectRequest) (*storagev1.GetObjectResponse, error) {
	f.get = req
	return &storagev1.GetObjectResponse{Content: &storagev1.GetObjectResponse_Text{Text: "saved result\n"}}, nil
}

func (f *fakeObjectServer) ListObjects(_ context.Context, req *storagev1.ListObjectsRequest) (*storagev1.ListObjectsResponse, error) {
	f.listed = req
	return &storagev1.ListObjectsResponse{Objects: []*storagev1.ObjectInfo{{Key: "reports/a.md", Size: 3}}}, nil
}

func TestBucketsObjectsPut_SendsTheFilesBytes(t *testing.T) {
	// Arrange
	fake := &fakeObjectServer{}
	f, stdout := newTestFactory(t, fake)
	path := filepath.Join(t.TempDir(), "r.md")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	err := execStorageCommand(t, f, stdout, "buckets", "objects", "put", "assets", "reports/r.md", "--project", "p-1", "--file", path, "--content-type", "text/markdown")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if string(fake.put.GetData()) != "hello" || fake.put.BucketName != "assets" || fake.put.Key != "reports/r.md" || fake.put.ContentType != "text/markdown" {
		t.Errorf("PutObject got %+v", fake.put)
	}
}

func TestBucketsObjectsPut_refusesAFileOverTheLimitWithoutSendingIt(t *testing.T) {
	fake := &fakeObjectServer{}
	f, stdout := newTestFactory(t, fake)
	path := filepath.Join(t.TempDir(), "big")
	if err := os.WriteFile(path, make([]byte, 256<<10+1), 0o600); err != nil {
		t.Fatal(err)
	}

	err := execStorageCommand(t, f, stdout, "buckets", "objects", "put", "assets", "big", "--project", "p-1", "--file", path)

	if err == nil || !strings.Contains(err.Error(), "262144") || fake.put != nil {
		t.Errorf("err = %v, sent = %v", err, fake.put != nil)
	}
}

func TestBucketsObjectsGet_WritesTheContentAsIs(t *testing.T) {
	fake := &fakeObjectServer{}
	f, stdout := newTestFactory(t, fake)

	err := execStorageCommand(t, f, stdout, "buckets", "objects", "get", "assets", "reports/r.md", "--project", "p-1")

	if err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "saved result\n" || fake.get.Key != "reports/r.md" {
		t.Errorf("stdout = %q, request = %+v", stdout.String(), fake.get)
	}
}

func TestBucketsObjectsList_SendsThePrefixAndPrintsKeys(t *testing.T) {
	fake := &fakeObjectServer{}
	f, stdout := newTestFactory(t, fake)

	err := execStorageCommand(t, f, stdout, "buckets", "objects", "list", "assets", "--project", "p-1", "--prefix", "reports/")

	if err != nil {
		t.Fatal(err)
	}
	if fake.listed.Prefix != "reports/" || !strings.Contains(stdout.String(), "reports/a.md") {
		t.Errorf("stdout = %q, request = %+v", stdout.String(), fake.listed)
	}
}
