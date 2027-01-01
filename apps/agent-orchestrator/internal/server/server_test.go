package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

type fakeWorks struct {
	calls []string
	err   error
	stuck bool
}

func (f *fakeWorks) call(parts ...string) error {
	f.calls = append(f.calls, strings.Join(parts, "|"))
	return f.err
}

func (f *fakeWorks) Submit(_ context.Context, s work.Submission) (work.Work, error) {
	return work.Work{ID: "w1", State: work.StateQueued, Issue: s.Issue}, f.call(append([]string{"submit", s.Issue, s.Key, s.By, string(s.Priority)}, s.DependsOn...)...)
}
func (f *fakeWorks) Get(_ context.Context, id string) (work.Work, error) {
	return work.Work{ID: id, Issue: "text"}, f.call("get", id)
}
func (f *fakeWorks) List(context.Context) ([]work.Work, error) { return nil, f.call("list") }
func (f *fakeWorks) Cancel(_ context.Context, id, by string) (work.Work, error) {
	return work.Work{ID: id}, f.call("cancel", id, by)
}
func (f *fakeWorks) Answer(_ context.Context, id string, number int, answer, by string) (work.Work, error) {
	return work.Work{ID: id}, f.call("answer", id, strconv.Itoa(number), answer, by)
}
func (f *fakeWorks) Pause(_ context.Context, by string) error  { return f.call("pause", by) }
func (f *fakeWorks) Resume(_ context.Context, by string) error { return f.call("resume", by) }
func (f *fakeWorks) Status(context.Context) (work.Status, error) {
	return work.Status{Paused: true}, f.call("status")
}
func (f *fakeWorks) Healthy() bool { return !f.stuck }

func do(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set("Idempotency-Key", "key")
	r.Header.Set("X-Minerva-Principal-Id", "me")
	h.ServeHTTP(w, r)
	return w
}

func TestSubmitAcceptsAnIssue(t *testing.T) {
	works := &fakeWorks{}
	w := do(New(works), http.MethodPost, "/works", `{"issue":"  fix the typo  ","priority":"high","depends_on":["a","b"]}`)

	if w.Code != http.StatusAccepted || w.Header().Get("Location") != "/works/w1" {
		t.Fatalf("status = %d, Location = %q", w.Code, w.Header().Get("Location"))
	}
	var got work.Work
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.ID != "w1" || got.Issue != "" {
		t.Errorf("body = %s (%v)", w.Body, err)
	}
	if len(works.calls) != 1 || works.calls[0] != "submit|fix the typo|key|me|high|a|b" {
		t.Errorf("calls = %q", works.calls)
	}
}

func TestSubmitRefusals(t *testing.T) {
	cases := []struct {
		name, body string
		err        error
		want       int
	}{
		{"full", `{"issue":"x"}`, work.ErrFull, http.StatusTooManyRequests},
		{"no database", `{"issue":"x"}`, errors.New("dial db-host"), http.StatusServiceUnavailable},
		{"not JSON", `issue=x`, nil, http.StatusBadRequest},
		{"empty", `{"issue":"  "}`, nil, http.StatusBadRequest},
		{"unknown field", `{"issue":"x","repo":"o/other"}`, nil, http.StatusBadRequest},
		{"priority", `{"issue":"x","priority":"urgent"}`, nil, http.StatusBadRequest},
		{"too many dependencies", `{"issue":"x","depends_on":["a"` + strings.Repeat(`,"a"`, maxDependencies) + `]}`, nil, http.StatusBadRequest},
		{"unknown dependency", `{"issue":"x","depends_on":["a"]}`, work.ErrNoDependency, http.StatusBadRequest},
		{"two values", `{"issue":"x"}{}`, nil, http.StatusBadRequest},
		{"too large", `{"issue":"` + strings.Repeat("a", maxBodyBytes) + `"}`, nil, http.StatusRequestEntityTooLarge},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := do(New(&fakeWorks{err: c.err}), http.MethodPost, "/works", c.body)
			if w.Code != c.want || strings.Contains(w.Body.String(), "db-host") {
				t.Errorf("status = %d, want %d (%s)", w.Code, c.want, w.Body)
			}
		})
	}
}

func TestSubmitRefusesALongKey(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/works", strings.NewReader(`{"issue":"x"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Idempotency-Key", strings.Repeat("k", maxKeyBytes+1))
	w := httptest.NewRecorder()

	New(&fakeWorks{}).ServeHTTP(w, r)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d", w.Code)
	}
}

// A cross-site form cannot set this content type, so requiring it stops a browser from changing
// anything.
func TestChangesNeedJSONContentType(t *testing.T) {
	for _, path := range []string{"/works", "/works/w1/cancel", "/works/w1/questions/1/answer", "/pause", "/resume"} {
		works := &fakeWorks{}
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"issue":"x"}`))
		r.Header.Set("Content-Type", "text/plain")

		New(works).ServeHTTP(w, r)

		if w.Code != http.StatusUnsupportedMediaType || len(works.calls) != 0 {
			t.Errorf("%s: status = %d, calls = %q", path, w.Code, works.calls)
		}
	}
}

func TestPaths(t *testing.T) {
	for _, c := range []struct {
		method, path string
		err          error
		want         int
		call, body   string
	}{
		{"GET", "/works", nil, 200, "list", `{"works":[]}`},
		{"GET", "/works/w1", nil, 200, "get|w1", `"issue":"text"`},
		{"GET", "/works/w1", work.ErrNotFound, 404, "get|w1", "no such work"},
		{"POST", "/works/w1/cancel", nil, 200, "cancel|w1|me", `"id":"w1"`},
		{"POST", "/works/w1/cancel", work.ErrEnded, 409, "cancel|w1|me", "ended"},
		{"POST", "/pause", nil, 200, "pause|me", `"paused":true`},
		{"POST", "/resume", nil, 200, "resume|me", `"paused":true`},
		{"POST", "/resume", work.ErrUnavailable, 503, "resume|me", "database"},
		{"GET", "/status", nil, 200, "status", `"paused":true`},
	} {
		works := &fakeWorks{err: c.err}
		body := ""
		if c.method == "POST" {
			body = "{}"
		}
		w := do(New(works), c.method, c.path, body)
		if w.Code != c.want || works.calls[0] != c.call || !strings.Contains(w.Body.String(), c.body) {
			t.Errorf("%s %s = %d %s, calls = %q", c.method, c.path, w.Code, w.Body, works.calls)
		}
	}
}

func TestAnswer(t *testing.T) {
	const path = "/works/w1/questions/2/answer"
	for name, c := range map[string]struct {
		path, body string
		err        error
		want       int
		call       string
	}{
		"answered":      {path, `{"answer":" B "}`, nil, 200, "answer|w1|2|B|me"},
		"not asked":     {path, `{"answer":"B"}`, work.ErrNoQuestion, 409, "answer|w1|2|B|me"},
		"no such work":  {path, `{"answer":"B"}`, work.ErrNotFound, 404, "answer|w1|2|B|me"},
		"empty":         {path, `{"answer":" "}`, nil, 400, ""},
		"another field": {path, `{"issue":"B"}`, nil, 400, ""},
		"no number":     {"/works/w1/questions/x/answer", `{"answer":"B"}`, nil, 404, ""},
		"too large":     {path, `{"answer":"` + strings.Repeat("a", maxBodyBytes) + `"}`, nil, 413, ""},
	} {
		works := &fakeWorks{err: c.err}
		w := do(New(works), http.MethodPost, c.path, c.body)
		if w.Code != c.want || strings.Join(works.calls, ",") != c.call {
			t.Errorf("%s: status = %d %s, calls = %q", name, w.Code, w.Body, works.calls)
		}
	}
}

func TestHealth(t *testing.T) {
	if w := do(New(&fakeWorks{err: work.ErrUnavailable}), "GET", "/healthz", ""); w.Code != http.StatusOK {
		t.Errorf("status = %d", w.Code)
	}
	if w := do(New(&fakeWorks{stuck: true}), "GET", "/healthz", ""); w.Code != http.StatusInternalServerError {
		t.Errorf("status = %d", w.Code)
	}
}
