package codehost

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

const (
	// ciPageSize keeps a page of runs, which GitHub describes at length, below maxResponseBytes.
	ciPageSize = 30
	// maxCIPages bounds how much is read about one commit.
	maxCIPages = 5
	// maxCIFailures is how many failed jobs are reported.
	maxCIFailures = 3
	// maxLogBytes is about how much of a job's log is kept, and maxLogRead how much is read for it.
	maxLogBytes = 12 << 10
	maxLogRead  = 64 << 20
	maxLogLine  = 64 << 10
	// errorMark begins the line that says why a step failed. What follows it is cleaning up.
	errorMark = "##[error]"
)

// workflowRun is what GitHub says about one run of a workflow.
type workflowRun struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	WorkflowID int64  `json:"workflow_id"`
	Event      string `json:"event"`
	HeadBranch string `json:"head_branch"`
	HeadSHA    string `json:"head_sha"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	// RunStartedAt is when the latest attempt began: to run the run again sets it anew.
	RunStartedAt time.Time `json:"run_started_at"`
}

type workflowJob struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Conclusion string `json:"conclusion"`
	Steps      []struct {
		Name       string `json:"name"`
		Conclusion string `json:"conclusion"`
	} `json:"steps"`
}

// failed says whether the job ran and failed. One without steps never got a machine.
func (j workflowJob) failed() bool { return failedConclusion(j.Conclusion) && len(j.Steps) > 0 }

func failedConclusion(conclusion string) bool {
	return conclusion == "failure" || conclusion == "timed_out"
}

// CI implements Host with the runs of GitHub Actions. Other CI services are not looked at.
func (g *GitHub) CI(ctx context.Context, commit string) (CIReport, error) {
	runs, err := g.latestRuns(ctx, commit)
	return g.report(ctx, runs, err)
}

// BranchCI implements Host. Only what a push to the branch started is looked at: a scheduled workflow, or one
// that a comment started, runs on the same commit and says nothing about the change in it.
func (g *GitHub) BranchCI(ctx context.Context, commit, branch string) (CIReport, error) {
	runs, err := g.latestRuns(ctx, commit)
	runs = slices.DeleteFunc(runs, func(run workflowRun) bool { return run.Event != "push" || run.HeadBranch != branch })
	return g.report(ctx, runs, err)
}

// report is what runs came to. err is that of listing them.
func (g *GitHub) report(ctx context.Context, runs []workflowRun, err error) (CIReport, error) {
	if err != nil {
		return CIReport{}, fmt.Errorf("read the results of CI: %w", unreadable(err))
	}
	var failed []workflowRun
	var passed []string
	notRun, pending := false, false
	var started time.Time
	for _, run := range runs {
		if run.Status != "completed" {
			pending = true
			if run.RunStartedAt.After(started) {
				started = run.RunStartedAt
			}
			continue
		}
		switch {
		case failedConclusion(run.Conclusion):
			failed = append(failed, run)
		case run.Conclusion == "success":
			passed = append(passed, run.Name)
		case run.Conclusion != "skipped" && run.Conclusion != "neutral":
			// It was canceled, waits for a person's approval, or could not start.
			notRun = true
		}
	}
	if pending {
		return CIReport{State: CIPending, Started: started}, nil
	}
	report := CIReport{Passed: passed}
	for _, run := range failed {
		failures, err := g.failures(ctx, run, maxCIFailures-len(report.Failures))
		if err != nil {
			return CIReport{}, fmt.Errorf("read the results of CI: %w", unreadable(err))
		}
		// GitHub also calls it a failure if it starts no job, such as for an account without money.
		notRun = notRun || len(failures) == 0
		report.Failures = append(report.Failures, failures...)
		if len(report.Failures) >= maxCIFailures {
			break
		}
	}
	switch {
	case len(report.Failures) > 0:
		report.State = CIFailed
	case notRun:
		report.State = CINotRun
	case len(passed) > 0:
		report.State = CIPassed
	}
	return report, nil
}

// unreadable tells a token that may not read CI from one that is not accepted at all. The first can
// still do everything else.
func unreadable(err error) error {
	var refused *refusal
	if errors.As(err, &refused) && fault.KindOf(err) != fault.Temporary &&
		(refused.status == http.StatusForbidden || refused.status == http.StatusNotFound) {
		return fmt.Errorf("%w: %w", ErrCIUnreadable, err)
	}
	return err
}

// latestRuns returns the runs on a commit, of each workflow and event only the one that counts.
func (g *GitHub) latestRuns(ctx context.Context, commit string) ([]workflowRun, error) {
	type trigger struct {
		workflow int64
		event    string
	}
	newest := map[trigger]int{}
	var runs []workflowRun
	err := g.pages(ctx, "/actions/runs", url.Values{"head_sha": {commit}}, func(body []byte) (int, int, error) {
		var page struct {
			Total int           `json:"total_count"`
			Runs  []workflowRun `json:"workflow_runs"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return 0, 0, fmt.Errorf("%w: GitHub's answer has another form", ErrCIUnreadable)
		}
		for _, run := range page.Runs {
			// GitHub ignores a filter it does not understand.
			if run.HeadSHA != commit {
				continue
			}
			key := trigger{run.WorkflowID, run.Event}
			at, seen := newest[key]
			switch {
			case !seen:
				newest[key] = len(runs)
				runs = append(runs, run)
			case counts(run, runs[at]):
				runs[at] = run
			}
		}
		return len(page.Runs), page.Total, nil
	})
	return runs, err
}

// counts says whether run is to be looked at instead of other, of the same workflow and event. A new
// description or label of the pull request can start a run that leaves out what failed, so a newer run
// does not make up for a failure. To run the failed one again gives no new run.
func counts(run, other workflowRun) bool {
	rank := func(r workflowRun) int {
		switch {
		case r.Status != "completed":
			return 3
		case failedConclusion(r.Conclusion):
			return 2
		case r.Conclusion != "skipped" && r.Conclusion != "neutral":
			return 1
		}
		return 0
	}
	if rank(run) != rank(other) {
		return rank(run) > rank(other)
	}
	// Of two that are not done, the one that was started last says how long CI has run.
	if run.Status != "completed" && !run.RunStartedAt.Equal(other.RunStartedAt) {
		return run.RunStartedAt.After(other.RunStartedAt)
	}
	return run.ID > other.ID
}

// failures returns the jobs of a run that began and failed, at most limit.
func (g *GitHub) failures(ctx context.Context, run workflowRun, limit int) ([]CIFailure, error) {
	var jobs []workflowJob
	if err := g.pages(ctx, fmt.Sprintf("/actions/runs/%d/jobs", run.ID), nil, func(body []byte) (int, int, error) {
		var page struct {
			Total int           `json:"total_count"`
			Jobs  []workflowJob `json:"jobs"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return 0, 0, fmt.Errorf("%w: GitHub's answer has another form", ErrCIUnreadable)
		}
		jobs = append(jobs, page.Jobs...)
		return len(page.Jobs), page.Total, nil
	}); err != nil && (!errors.Is(err, errTooMuch) || !slices.ContainsFunc(jobs, workflowJob.failed)) {
		return nil, err
	}
	var found []CIFailure
	for _, job := range jobs {
		if !job.failed() {
			continue
		}
		failure := CIFailure{Workflow: run.Name, Job: job.Name}
		for _, step := range job.Steps {
			if failedConclusion(step.Conclusion) {
				failure.Steps = append(failure.Steps, step.Name)
			}
		}
		log, err := g.jobLog(ctx, job.ID)
		if err != nil {
			return nil, err
		}
		failure.Log = log
		if found = append(found, failure); len(found) == limit {
			break
		}
	}
	return found, nil
}

// pages reads one page after another. read returns how many entries the page has and how many there
// are in all.
func (g *GitHub) pages(ctx context.Context, path string, query url.Values, read func(body []byte) (entries, total int, err error)) error {
	if query == nil {
		query = url.Values{}
	}
	query.Set("per_page", fmt.Sprint(ciPageSize))
	for page, seen := 1, 0; page <= maxCIPages; page++ {
		query.Set("page", fmt.Sprint(page))
		body, err := g.call(ctx, http.MethodGet, path+"?"+query.Encode(), nil, http.StatusOK)
		if err != nil {
			return err
		}
		entries, total, err := read(body)
		if err != nil {
			return err
		}
		if seen += entries; entries == 0 || seen >= total {
			return nil
		}
	}
	return errTooMuch
}

// jobLog returns the part of a job's log that ends with its failure, or "" if GitHub has no log.
func (g *GitHub) jobLog(ctx context.Context, id int64) (string, error) {
	_, header, err := g.send(ctx, http.MethodGet, fmt.Sprintf("/actions/jobs/%d/logs", id), nil, http.StatusFound)
	if refused := (*refusal)(nil); errors.As(err, &refused) && (refused.status == http.StatusNotFound || refused.status == http.StatusGone) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// The address is a credential itself: it is in no error, and is not sent the token.
	location, err := url.Parse(header.Get("Location"))
	if err != nil || location.Scheme != "https" {
		return "", errors.New("GitHub gave no usable address for a log")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, location.String(), nil)
	if err != nil {
		return "", errors.New("GitHub gave no usable address for a log")
	}
	response, err := g.Client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fault.Mark(errors.New("a log could not be downloaded"), fault.Temporary)
	}
	defer func() { _ = response.Body.Close() }()
	switch {
	case response.StatusCode == http.StatusNotFound:
		return "", nil
	case response.StatusCode != http.StatusOK:
		return "", fault.Mark(fmt.Errorf("the download of a log was answered with %d", response.StatusCode), fault.Temporary)
	}
	log, err := failingPart(io.LimitReader(response.Body, maxLogRead))
	if err != nil {
		return "", fault.Mark(errors.New("a log could not be downloaded to its end"), fault.Temporary)
	}
	return log, nil
}

// errTooMuch means that there are more entries than are read.
var errTooMuch = fmt.Errorf("%w: there are too many", ErrCIUnreadable)

var (
	logTime        = regexp.MustCompile(`^\x{FEFF}?\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d+Z ?`)
	terminalColors = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
)

// logPart is the last lines of a log, about maxLogBytes of them.
type logPart struct {
	lines []string
	size  int
}

func (p *logPart) add(line string) {
	p.lines = append(p.lines, line)
	p.size += len(line) + 1
	for p.size > maxLogBytes && len(p.lines) > 1 {
		p.size -= len(p.lines[0]) + 1
		p.lines = p.lines[1:]
	}
}

// failingPart returns what comes before the last error that a log reports, and that error. Without
// one it is the end of the log. No line is cut, so that a secret in it can still be recognized.
func failingPart(log io.Reader) (string, error) {
	// Each line moves from one part to the other at most once: the change decides how many errors there
	// are.
	var failing, after logPart
	reader := bufio.NewReaderSize(log, maxLogLine)
	for {
		piece, long, err := reader.ReadLine()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		line := logTime.ReplaceAllString(string(piece), "")
		if strings.Contains(line, "\x1b") {
			line = terminalColors.ReplaceAllString(line, "")
		}
		line = strings.ToValidUTF8(line, "")
		if long {
			line = "[a line that is too long to show]"
		}
		for long && err == nil {
			_, long, err = reader.ReadLine()
		}
		after.add(line)
		if strings.HasPrefix(line, errorMark) {
			for _, line := range after.lines {
				failing.add(line)
			}
			after = logPart{}
		}
	}
	if len(failing.lines) == 0 {
		failing = after
	}
	return strings.Join(failing.lines, "\n"), nil
}
