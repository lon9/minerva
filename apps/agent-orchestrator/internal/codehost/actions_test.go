package codehost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

// actions plays the part of GitHub that tells about workflow runs of the commit "c1".
type actions struct {
	runs, jobs string
	// unseen is how many more jobs GitHub says there are.
	unseen int
	log    string
	// status, if set, is the answer to every request about runs, and logStatus to one for a log.
	status, logStatus int
	// logAuth is the Authorization that the download was sent.
	logAuth *string
}

func (a actions) host(t *testing.T) *GitHub {
	t.Helper()
	var host *GitHub
	host = fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		count := func(list string) int {
			var entries []any
			if err := json.Unmarshal([]byte("["+list+"]"), &entries); err != nil {
				t.Error(err)
			}
			return len(entries)
		}
		switch path := r.URL.Path; {
		case path == "/blob":
			if a.logAuth != nil {
				*a.logAuth = r.Header.Get("Authorization")
			}
			_, _ = io.WriteString(w, a.log)
		case a.status != 0:
			w.WriteHeader(a.status)
			_, _ = io.WriteString(w, `{"message":"no"}`)
		case path == "/repos/o/r/actions/runs":
			if r.URL.Query().Get("head_sha") != "c1" {
				t.Errorf("query = %s", r.URL.RawQuery)
			}
			_, _ = fmt.Fprintf(w, `{"total_count":%d,"workflow_runs":[%s]}`, count(a.runs), a.runs)
		case strings.HasSuffix(path, "/jobs"):
			_, _ = fmt.Fprintf(w, `{"total_count":%d,"jobs":[%s]}`, count(a.jobs)+a.unseen, a.jobs)
		case strings.HasSuffix(path, "/logs"):
			if a.logStatus != 0 {
				w.WriteHeader(a.logStatus)
				return
			}
			w.Header().Set("Location", host.APIURL+"/blob?sig=address-secret")
			w.WriteHeader(http.StatusFound)
		default:
			t.Errorf("request for %s", path)
		}
	})
	return host
}

func aRun(id, workflow int, event, status, conclusion string) string {
	return fmt.Sprintf(`{"id":%d,"name":"CI","workflow_id":%d,"event":%q,"head_sha":"c1","status":%q,"conclusion":%q}`, id, workflow, event, status, conclusion)
}

const (
	failedJob    = `{"id":5,"name":"test","conclusion":"failure","steps":[{"name":"Set up","conclusion":"success"},{"name":"go test","conclusion":"failure"}]}`
	unstartedJob = `{"id":6,"name":"lint","conclusion":"failure","steps":[]}`
	passedJob    = `{"id":7,"name":"build","conclusion":"success","steps":[{"name":"x","conclusion":"success"}]}`
)

func TestWhatCISays(t *testing.T) {
	done := func(conclusion string) string { return aRun(1, 1, "push", "completed", conclusion) }
	for name, c := range map[string]struct {
		runs, jobs string
		want       CIState
	}{
		"nothing ran":                    {"", "", CINone},
		"everything was skipped":         {done("skipped"), "", CINone},
		"a run of another commit":        {strings.Replace(done("success"), "c1", "c2", 1), "", CINone},
		"passed":                         {done("success") + "," + aRun(2, 2, "push", "completed", "skipped"), "", CIPassed},
		"one is not done":                {done("failure") + "," + aRun(2, 2, "push", "in_progress", ""), failedJob, CIPending},
		"one failed":                     {done("success") + "," + aRun(2, 2, "push", "completed", "failure"), passedJob + "," + failedJob, CIFailed},
		"failed for one event only":      {done("success") + "," + aRun(2, 1, "pull_request", "completed", "failure"), failedJob, CIFailed},
		"failed, then passed in a newer": {aRun(8, 1, "push", "completed", "success") + "," + aRun(3, 1, "push", "completed", "failure"), failedJob, CIFailed},
		"failed, then skipped":           {aRun(8, 1, "push", "completed", "skipped") + "," + aRun(3, 1, "push", "completed", "failure") + "," + aRun(4, 2, "push", "completed", "success"), failedJob, CIFailed},
		"canceled for a newer one":       {aRun(3, 1, "push", "completed", "cancelled") + "," + aRun(8, 1, "push", "completed", "success"), "", CIPassed},
		"no job began":                   {done("failure"), unstartedJob, CINotRun},
		"could not start":                {done("startup_failure"), "", CINotRun},
		"canceled":                       {done("success") + "," + aRun(2, 2, "push", "completed", "cancelled"), "", CINotRun},
		"waits for an approval":          {done("action_required"), "", CINotRun},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := actions{runs: c.runs, jobs: c.jobs}.host(t).CI(context.Background(), "c1")
			if err != nil || got.State != c.want || (len(got.Failures) > 0) != (c.want == CIFailed) {
				t.Errorf("report = %+v, err = %v", got, err)
			}
		})
	}
}

func TestWhenTheRunsThatAreNotDoneWereStarted(t *testing.T) {
	started := func(id, workflow int, status, at string) string {
		return strings.Replace(aRun(id, workflow, "push", status, ""), "{", `{"run_started_at":"`+at+`",`, 1)
	}
	const early, late = "2026-12-27T01:00:00Z", "2026-12-27T09:00:00Z"
	for name, c := range map[string]struct{ runs, want string }{
		"one":                             {started(1, 1, "in_progress", early), early},
		"queued":                          {started(1, 1, "queued", early), early},
		"the last of two workflows":       {started(1, 1, "in_progress", late) + "," + started(2, 2, "in_progress", early), late},
		"an older run that was run again": {started(1, 1, "in_progress", late) + "," + started(2, 1, "in_progress", early), late},
		"one that is done does not count": {started(1, 1, "in_progress", early) + "," + started(2, 2, "completed", late), early},
		"not told":                        {aRun(1, 1, "push", "in_progress", ""), ""},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := actions{runs: c.runs}.host(t).CI(context.Background(), "c1")
			var want time.Time
			if c.want != "" {
				want, _ = time.Parse(time.RFC3339, c.want)
			}
			if err != nil || got.State != CIPending || !got.Started.Equal(want) {
				t.Errorf("report = %+v, err = %v", got, err)
			}
		})
	}
}

func TestAFailedJobIsReportedWithTheEndOfItsStep(t *testing.T) {
	auth := "unset"
	at := "2026-12-27T10:00:00.1234567Z "
	log := "\ufeff" + at + "##[group]Run go test\n" + at + "\x1b[31m--- FAIL: TestX\x1b[0m\n" + at + "##[error]Process completed with exit code 1.\n" + at + "Post job cleanup.\n"
	host := actions{runs: aRun(1, 1, "push", "completed", "failure"), jobs: failedJob, log: log, logAuth: &auth}.host(t)

	got, err := host.CI(context.Background(), "c1")

	if err != nil || len(got.Failures) != 1 {
		t.Fatalf("report = %+v, err = %v", got, err)
	}
	f := got.Failures[0]
	if f.Workflow != "CI" || f.Job != "test" || strings.Join(f.Steps, ",") != "go test" ||
		f.Log != "##[group]Run go test\n--- FAIL: TestX\n##[error]Process completed with exit code 1." {
		t.Errorf("failure = %+q", f)
	}
	if auth != "" {
		t.Errorf("the token went to the storage: %q", auth)
	}
}

func TestALogThatIsGoneLeavesTheFailure(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusGone} {
		got, err := actions{runs: aRun(1, 1, "push", "completed", "failure"), jobs: failedJob, logStatus: status}.host(t).CI(context.Background(), "c1")
		if err != nil || got.State != CIFailed || got.Failures[0].Log != "" {
			t.Errorf("%d: report = %+v, err = %v", status, got, err)
		}
	}
}

func TestTheAddressOfALogIsInNoError(t *testing.T) {
	host := actions{runs: aRun(1, 1, "push", "completed", "failure"), jobs: failedJob}.host(t)
	host.Client.Transport = refusing{host.Client.Transport}
	_, err := host.CI(context.Background(), "c1")
	if err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "/blob") || fault.KindOf(err) != fault.Temporary {
		t.Errorf("err = %v", err)
	}
}

type refusing struct{ next http.RoundTripper }

func (r refusing) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Path == "/blob" {
		return nil, errors.New("connection reset")
	}
	return r.next.RoundTrip(request)
}

func TestATokenThatMayNotReadCI(t *testing.T) {
	for status, want := range map[int]bool{http.StatusForbidden: true, http.StatusNotFound: true, http.StatusUnauthorized: false, http.StatusBadGateway: false} {
		_, err := actions{status: status}.host(t).CI(context.Background(), "c1")
		if err == nil || errors.Is(err, ErrCIUnreadable) != want {
			t.Errorf("%d: err = %v", status, err)
		}
	}
}

func TestTheFailingPartIsBounded(t *testing.T) {
	filler := strings.Repeat("0123456789\n", maxLogBytes)
	for name, c := range map[string]struct{ log, end string }{
		"an error far from both ends": {filler + "cause\n##[error]failed\n" + filler, "cause\n##[error]failed"},
		"no error":                    {filler + "last words\n", "last words"},
		"one endless line":            {strings.Repeat("x", 3*maxLogLine) + "\n##[error]failed\n", "too long to show]\n##[error]failed"},
		"nothing but errors":          {strings.Repeat("##[error]x\n", 1<<20) + "##[error]failed\n", "##[error]failed"},
	} {
		got, err := failingPart(strings.NewReader(c.log))
		if err != nil || !strings.HasSuffix(got, c.end) || len(got) > maxLogBytes+1 {
			t.Errorf("%s: %d bytes that end with %q, err = %v", name, len(got), got[max(0, len(got)-40):], err)
		}
	}
}

func TestUpdatePullRequestReplacesTheDescriptionOnly(t *testing.T) {
	var method, path string
	var sent map[string]any
	host := fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&sent)
	})
	if err := host.UpdatePullRequest(context.Background(), 7, request); err != nil {
		t.Fatal(err)
	}
	if body, _ := sent["body"].(string); method != http.MethodPatch || path != "/repos/o/r/pulls/7" || len(sent) != 1 || !strings.Contains(body, "Done") {
		t.Errorf("%s %s %v", method, path, sent)
	}
}

func TestMoreJobsThanAreReadDoNotFailTheWork(t *testing.T) {
	for name, jobs := range map[string]string{"none is seen to fail": passedJob, "one is": failedJob} {
		got, err := actions{runs: aRun(1, 1, "push", "completed", "failure"), jobs: jobs, unseen: 400}.host(t).CI(context.Background(), "c1")
		if name == "one is" && (err != nil || got.State != CIFailed) || name != "one is" && !errors.Is(err, ErrCIUnreadable) {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
}
