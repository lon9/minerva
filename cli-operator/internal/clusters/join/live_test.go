package join_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli-operator/internal/clusters/join"
)

func TestExecRunner_PassesTheEnvironmentAndStandardInput(t *testing.T) {
	t.Setenv("MINERVA_TEST_JOIN", "outer")
	var out strings.Builder

	err := join.ExecRunner(&out)(context.Background(), join.Command{
		Name: "sh", Args: []string{"-c", `echo "$MINERVA_TEST_JOIN"; cat`},
		Env: map[string]string{"MINERVA_TEST_JOIN": "inner"}, Stdin: strings.NewReader("from stdin"),
	})

	if err != nil || out.String() != "inner\nfrom stdin" {
		t.Errorf("out = %q, %v", out.String(), err)
	}
}

func TestExecRunner_ReportsTheExitStatus(t *testing.T) {
	err := join.ExecRunner(&strings.Builder{})(context.Background(), join.Command{Name: "sh", Args: []string{"-c", "exit 3"}})

	if err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Errorf("err = %v", err)
	}
}

func TestFetchHTTP_RefusesAnythingButOK(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("kind: Namespace"))
	}))
	defer server.Close()

	body, err := join.FetchHTTP(context.Background(), server.URL+"/ok")
	if err != nil || string(body) != "kind: Namespace" {
		t.Errorf("body = %q, %v", body, err)
	}
	if _, err := join.FetchHTTP(context.Background(), server.URL+"/missing"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("err = %v", err)
	}
}
