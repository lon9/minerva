package codehost

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

func TestFileReadsTheDefaultBranch(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("a: 1\n"))
	good := fmt.Sprintf(`{"type":"file","encoding":"base64","size":5,"content":"%s\n%s\n"}`, encoded[:4], encoded[4:])
	for name, c := range map[string]struct {
		status  int
		body    string
		limit   int
		missing bool
		ok      bool
	}{
		"a file":      {status: http.StatusOK, body: good, limit: 5, ok: true},
		"too large":   {status: http.StatusOK, body: good, limit: 4},
		"none":        {status: http.StatusNotFound, body: `{}`, limit: 5, missing: true},
		"a directory": {status: http.StatusOK, body: `[]`, limit: 5},
		"a link":      {status: http.StatusOK, body: `{"type":"symlink","size":0}`, limit: 5},
		"cut off":     {status: http.StatusOK, body: `{"type":"file","encoding":"base64","size":5,"content":""}`, limit: 5},
	} {
		t.Run(name, func(t *testing.T) {
			host := fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/repos/o/r/contents/.a b.yaml" || r.URL.RawQuery != "" {
					t.Errorf("asked for %s", r.URL)
				}
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			})
			got, err := host.File(context.Background(), ".a b.yaml", c.limit)
			if (err == nil) != c.ok || c.ok && string(got) != "a: 1\n" || errors.Is(err, fs.ErrNotExist) != c.missing {
				t.Errorf("file = %q, err = %v", got, err)
			}
		})
	}
	away := fakeGitHub(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	if _, err := away.File(context.Background(), "x", 5); fault.KindOf(err) != fault.Temporary {
		t.Errorf("err = %v", err)
	}
}
