package codehost

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

func TestFindPullRequest(t *testing.T) {
	const (
		closed = `{"html_url":"https://x/1","state":"closed","merged_at":null,"head":{"ref":"agent/1"}}`
		merged = `{"html_url":"https://x/2","state":"closed","merged_at":"2026-01-01T00:00:00Z","head":{"ref":"agent/1"}}`
		open   = `{"html_url":"https://x/3","number":3,"state":"open","merged_at":null,"head":{"ref":"agent/1"}}`
		other  = `{"html_url":"https://x/4","state":"open","merged_at":null,"head":{"ref":"agent/2"}}`
	)
	for body, want := range map[string]Existing{
		"":                  {},
		other:               {},
		closed:              {URL: "https://x/1", Closed: true},
		merged:              {URL: "https://x/2", Merged: true},
		open + "," + closed: {URL: "https://x/3", Number: 3},
		closed + "," + open: {URL: "https://x/3", Number: 3},
	} {
		var query string
		host := fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) {
			query = r.Method + " " + r.URL.RequestURI()
			_, _ = io.WriteString(w, "["+body+"]")
		})

		got, found, err := host.FindPullRequest(context.Background(), "agent/1")

		if err != nil || got != want || found != (want.URL != "") {
			t.Errorf("%s: got %+v, %v, %v", body, got, found, err)
		}
		if query != "GET /repos/o/r/pulls?head=o%3Aagent%2F1&state=all" {
			t.Errorf("request = %s", query)
		}
	}
}

func TestGitHubsRefusalsAreToldApart(t *testing.T) {
	for name, c := range map[string]struct {
		status       int
		header, body string
		want         fault.Kind
	}{
		"bad token":            {401, "", `{}`, fault.Credential},
		"no permission":        {403, "", `{"message":"Resource not accessible by personal access token"}`, fault.Credential},
		"rate limit":           {403, "X-RateLimit-Remaining: 0", `{}`, fault.Temporary},
		"secondary rate limit": {403, "", `{"message":"You have exceeded a secondary rate limit"}`, fault.Temporary},
		"told to wait":         {403, "Retry-After: 60", `{}`, fault.Temporary},
		"server error":         {502, "", ``, fault.Temporary},
		"invalid":              {422, "", `{}`, fault.Permanent},
	} {
		host := fakeGitHub(t, func(w http.ResponseWriter, _ *http.Request) {
			if name, value, ok := strings.Cut(c.header, ": "); ok {
				w.Header().Set(name, value)
			}
			w.WriteHeader(c.status)
			_, _ = io.WriteString(w, c.body)
		})
		_, findErr := host.OpenPullRequest(context.Background(), request)
		_, _, openErr := host.FindPullRequest(context.Background(), "agent/1")
		for _, err := range []error{findErr, openErr} {
			if err == nil || fault.KindOf(err) != c.want {
				t.Errorf("%s: err = %v, kind = %d", name, err, fault.KindOf(err))
			}
		}
	}
}
