package project

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

const (
	listA  = `[{"id":"a","api_server_url":"https://a:6443","oidc_issuer":"https://a:6443","jwks_url":"https://a:6443/openid/v1/jwks","arch":"amd64"}]`
	listAB = `[{"id":"a","api_server_url":"https://a:6443","oidc_issuer":"https://a:6443","jwks_url":"https://a:6443/openid/v1/jwks","arch":"amd64"},` +
		`{"id":"b","api_server_url":"https://b:6443","oidc_issuer":"https://b:6443","jwks_url":"https://b:6443/openid/v1/jwks","arch":"arm64"}]`
)

func writeList(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestClusterListFile_RegistersTheListAtStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clusters.json")
	writeList(t, path, listAB)
	repo := &fakeClusterRegistrar{}

	f, err := NewClusterListFile(context.Background(), path, repo, false)

	if err != nil {
		t.Fatalf("NewClusterListFile: %v", err)
	}
	if want := []string{"register a", "register b"}; !slices.Equal(repo.calls, want) {
		t.Errorf("calls = %v, want %v", repo.calls, want)
	}
	if !slices.Equal(f.IDs(), []string{"a", "b"}) {
		t.Errorf("IDs = %v, want [a b]", f.IDs())
	}
}

func TestClusterListFile_RejectsAListThatDoesNotParseAtStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clusters.json")
	writeList(t, path, `[{"id":"a","typo":1}]`)

	if _, err := NewClusterListFile(context.Background(), path, &fakeClusterRegistrar{}, false); err == nil {
		t.Fatal("a list with an unknown field started, want an error")
	}
}

func TestClusterListFile_WithoutAPathHasNoClustersAndStillDrainsAnUnusedDefault(t *testing.T) {
	repo := &fakeClusterRegistrar{}

	f, err := NewClusterListFile(context.Background(), "", repo, true)

	if err != nil || len(f.IDs()) != 0 || !slices.Equal(repo.calls, []string{"drain default"}) {
		t.Fatalf("err = %v, ids = %v, calls = %v", err, f.IDs(), repo.calls)
	}
}

func TestClusterListFile_RefreshRegistersAClusterAddedToTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clusters.json")
	writeList(t, path, listA)
	repo := &fakeClusterRegistrar{}
	f, _ := NewClusterListFile(context.Background(), path, repo, false)
	writeList(t, path, listAB)

	err := f.Refresh(context.Background())

	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if want := []string{"register a", "register a", "register b"}; !slices.Equal(repo.calls, want) {
		t.Errorf("calls = %v, want %v", repo.calls, want)
	}
	if !slices.Equal(f.IDs(), []string{"a", "b"}) {
		t.Errorf("IDs = %v, want [a b]", f.IDs())
	}
}

func TestClusterListFile_RefreshDoesNotSyncAnUnchangedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clusters.json")
	writeList(t, path, listA)
	repo := &fakeClusterRegistrar{}
	f, _ := NewClusterListFile(context.Background(), path, repo, true)
	before := len(repo.calls)

	if err := f.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	if len(repo.calls) != before {
		t.Errorf("calls = %v, want no more after an unchanged file (an operator's state change must not be undone)", repo.calls)
	}
}

func TestClusterListFile_RefreshKeepsThePreviousListWhenTheFileIsBad(t *testing.T) {
	for name, mutate := range map[string]func(path string){
		"does not parse": func(p string) { writeList(t, p, `[{"id":"a","typo":1}]`) },
		"is missing":     func(p string) { _ = os.Remove(p) },
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "clusters.json")
			writeList(t, path, listA)
			repo := &fakeClusterRegistrar{}
			f, _ := NewClusterListFile(context.Background(), path, repo, false)
			before := len(repo.calls)
			mutate(path)

			err := f.Refresh(context.Background())

			if err == nil {
				t.Error("Refresh succeeded, want an error")
			}
			if !slices.Equal(f.IDs(), []string{"a"}) || len(repo.calls) != before {
				t.Errorf("IDs = %v, calls = %v; want the previous list kept and nothing synced", f.IDs(), repo.calls)
			}
		})
	}
}

func TestClusterListFile_RefreshRetriesAfterASyncFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clusters.json")
	writeList(t, path, listA)
	repo := &fakeClusterRegistrar{}
	f, _ := NewClusterListFile(context.Background(), path, repo, false)
	writeList(t, path, listAB)
	repo.err = errors.New("db down")
	if err := f.Refresh(context.Background()); err == nil {
		t.Fatal("Refresh succeeded while the database was down")
	}
	if !slices.Equal(f.IDs(), []string{"a"}) {
		t.Errorf("IDs = %v, want the list that was synced", f.IDs())
	}
	repo.err = nil

	err := f.Refresh(context.Background())

	if err != nil || !slices.Equal(f.IDs(), []string{"a", "b"}) {
		t.Fatalf("Refresh = %v, IDs = %v; want the change synced on the retry", err, f.IDs())
	}
}

func TestClusterListFile_WatchSyncsAChangeUntilTheContextEnds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clusters.json")
	writeList(t, path, listA)
	f, _ := NewClusterListFile(context.Background(), path, &fakeClusterRegistrar{}, false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.Watch(ctx, 5*time.Millisecond, nil)

	writeList(t, path, listAB)

	deadline := time.Now().Add(2 * time.Second)
	for !slices.Equal(f.IDs(), []string{"a", "b"}) {
		if time.Now().After(deadline) {
			t.Fatal("the watch never picked up the change")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
