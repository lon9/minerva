package seaweedfs_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/lon9/minerva/services/storage/seaweedfs"
)

// lifecycleS3 serves one bucket's lifecycle configuration. The first write is
// overwritten at once, as by a replica that had read before it.
type lifecycleS3 struct {
	mu     sync.Mutex
	body   string
	writes int
}

func (s *lifecycleS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Method == http.MethodPut {
		body, _ := io.ReadAll(r.Body)
		if s.writes++; s.writes > 1 {
			s.body = string(body)
		}
		return
	}
	if s.body == "" {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `<Error><Code>NoSuchLifecycleConfiguration</Code></Error>`)
		return
	}
	_, _ = io.WriteString(w, s.body)
}

func TestS3Backend_ExpirePrefixWritesAgainWhenAnotherWriterDroppedTheRule(t *testing.T) {
	// Arrange
	fake := &lifecycleS3{}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	backend, err := seaweedfs.NewS3Backend(seaweedfs.Config{Endpoint: srv.URL, AccessKey: "a", SecretKey: "s"})
	if err != nil {
		t.Fatalf("NewS3Backend: %v", err)
	}

	// Act
	err = backend.ExpirePrefix(context.Background(), "bkt", "db-1/", 7)

	// Assert
	if err != nil {
		t.Fatalf("ExpirePrefix: %v", err)
	}
	if !strings.Contains(fake.body, "db-1/") || fake.writes != 2 {
		t.Fatalf("after %d writes the configuration is %q, want the rule written again", fake.writes, fake.body)
	}
}
