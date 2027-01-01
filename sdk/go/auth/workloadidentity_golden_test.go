package auth

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// Golden fixture shared with the other SDK languages (sdk/testdata/workloadidentity.json,
// docs/design/sdk-common-behavior.md section 5).

type wiResponse struct {
	Status int             `json:"status"`
	JSON   json.RawMessage `json:"json"`
}

type wiStep struct {
	AdvanceSeconds int              `json:"advanceSeconds"`
	TokenFile      *json.RawMessage `json:"tokenFile"`
	Response       *wiResponse      `json:"response"`
	Expect         struct {
		Token         string   `json:"token"`
		Error         bool     `json:"error"`
		ErrorContains string   `json:"errorContains"`
		Exchanged     []string `json:"exchanged"`
	} `json:"expect"`
}

func TestGolden_WorkloadIdentity(t *testing.T) {
	var fixture struct {
		Cases []struct {
			Name  string   `json:"name"`
			Steps []wiStep `json:"steps"`
		} `json:"cases"`
	}
	data, err := os.ReadFile("../../testdata/workloadidentity.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) { runWorkloadIdentityCase(t, tc.Steps) })
	}
}

func runWorkloadIdentityCase(t *testing.T, steps []wiStep) {
	t.Helper()
	// Arrange
	var mu sync.Mutex
	var exchanged []string
	var response wiResponse
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ProjectedToken string `json:"projectedToken"`
		}
		_ = json.Unmarshal(body, &req)
		mu.Lock()
		exchanged = append(exchanged, req.ProjectedToken)
		resp := response
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(max(resp.Status, 200))
		_, _ = w.Write(resp.JSON)
	}))
	t.Cleanup(srv.Close)

	path := filepath.Join(t.TempDir(), "token")
	clock := time.Unix(1_000_000, 0)
	wi := NewWorkloadIdentity(srv.URL, path)
	wi.now = func() time.Time { return clock }

	for i, step := range steps {
		clock = clock.Add(time.Duration(step.AdvanceSeconds) * time.Second)
		if step.TokenFile != nil {
			var content *string
			if err := json.Unmarshal(*step.TokenFile, &content); err != nil {
				t.Fatal(err)
			}
			if content == nil {
				_ = os.Remove(path)
			} else if err := os.WriteFile(path, []byte(*content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		mu.Lock()
		exchanged = nil
		response = wiResponse{}
		if step.Response != nil {
			response = *step.Response
		}
		mu.Unlock()

		// Act
		tok, err := wi.Token(context.Background())

		// Assert
		if step.Expect.Error {
			if err == nil || !strings.Contains(err.Error(), step.Expect.ErrorContains) {
				t.Fatalf("step %d: Token() error = %v, want containing %q", i, err, step.Expect.ErrorContains)
			}
		} else if err != nil || tok != step.Expect.Token {
			t.Fatalf("step %d: Token() = %q, %v; want %q", i, tok, err, step.Expect.Token)
		}
		mu.Lock()
		got := append([]string{}, exchanged...)
		mu.Unlock()
		if want := append([]string{}, step.Expect.Exchanged...); !reflect.DeepEqual(got, want) {
			t.Fatalf("step %d: exchanged %v, want %v", i, got, want)
		}
	}
}
