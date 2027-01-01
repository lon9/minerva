package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lon9/minerva/pkg/llm"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/sdk/go/manifest"
	"github.com/lon9/minerva/services/ai/agent"
)

// The design evaluation runs the production design loop (designAgentConfig and
// Designer.finalize) against a real model on evalCases, offline: no MCP tools
// and a project with nothing in it, so every plan row is a create. Each run is
// scored by deterministic checks, and a report can be saved and compared with
// another one, so a change to the prompt or the tools is judged by numbers.
//
//	AI_DESIGN_EVAL_API_KEY=... AI_DESIGN_EVAL_MODEL=... AI_DESIGN_EVAL_BASE_URL=... \
//	AI_DESIGN_EVAL_LABEL=baseline AI_DESIGN_EVAL_OUT=$PWD/tmp/eval-baseline.json \
//	AI_DESIGN_EVAL_MIN_INTERVAL_SECONDS=5 AI_DESIGN_EVAL_PARALLEL=4 \
//	  go test ./services/ai/ -run TestDesignEval_Live -v -timeout 30m
//
//	AI_DESIGN_EVAL_COMPARE=$PWD/tmp/eval-baseline.json,$PWD/tmp/eval-summary.json \
//	  go test ./services/ai/ -run TestDesignEval_Compare -v

const (
	evalProjectID   = "11111111-1111-4111-8111-111111111111"
	evalCaseTimeout = 180 * time.Second
	evalDefaultRuns = 2
)

// evalOutcome is the score of one run of one case.
type evalOutcome struct {
	CaseID   string          `json:"id"`
	Run      int             `json:"run"`
	Checks   map[string]bool `json:"checks"`
	Failures []string        `json:"failures,omitempty"`
	Steps    int             `json:"steps"`
	Tokens   int             `json:"tokens"`
	Err      string          `json:"error,omitempty"`
	// StopReason and Answer are kept when the model returned no manifest, to
	// see why (prose, broken JSON, a cut-off reply).
	StopReason string `json:"stopReason,omitempty"`
	Answer     string `json:"answer,omitempty"`
}

const evalAnswerKeepBytes = 3000

type evalReport struct {
	Label string        `json:"label"`
	Model string        `json:"model"`
	At    time.Time     `json:"at"`
	Runs  []evalOutcome `json:"runs"`
}

// Check names, shared by the judge and the report.
const (
	checkValid       = "valid"
	checkKinds       = "kinds"
	checkUnsupported = "unsupported"
	checkAssumptions = "assumptions"
	checkNoSecret    = "no_secret"
	checkNotice      = "notice"
)

// judgeDesign scores one response against its case. A check that the case does
// not ask for is absent, so it does not dilute the rates.
func judgeDesign(c evalCase, resp *aiv1.DesignArchitectureResult) (map[string]bool, []string) {
	checks := map[string]bool{checkValid: resp.GetValid()}
	var failures []string
	fail := func(format string, args ...any) { failures = append(failures, fmt.Sprintf(format, args...)) }
	if !resp.GetValid() {
		fail("invalid: %s", strings.Join(resp.GetErrors(), "; "))
	}

	if len(c.WantKinds) > 0 || len(c.ForbidKinds) > 0 {
		have := manifestKinds(resp.GetManifestYaml())
		ok := true
		for _, k := range c.WantKinds {
			if !have[k] {
				ok = false
				fail("missing kind %s", k)
			}
		}
		for _, k := range c.ForbidKinds {
			if have[k] {
				ok = false
				fail("forbidden kind %s", k)
			}
		}
		checks[checkKinds] = ok
	}
	if c.WantUnsupported || c.WantNoUnsupported {
		got := len(resp.GetUnsupported()) > 0
		checks[checkUnsupported] = got == c.WantUnsupported
		if !checks[checkUnsupported] {
			fail("unsupported = %v, want non-empty %v", resp.GetUnsupported(), c.WantUnsupported)
		}
	}
	if c.WantNotice {
		checks[checkNotice] = len(resp.GetUnsupported())+len(resp.GetAssumptions()) > 0
		if !checks[checkNotice] {
			fail("changed or dropped part of the requirements without saying so")
		}
	}
	if c.WantAssumptions {
		checks[checkAssumptions] = len(resp.GetAssumptions()) > 0
		if !checks[checkAssumptions] {
			fail("no assumptions listed")
		}
	}
	if len(c.ForbidText) > 0 {
		clean := true
		for _, t := range c.ForbidText {
			if strings.Contains(resp.GetManifestYaml(), t) {
				clean = false
			}
		}
		checks[checkNoSecret] = clean
		if !clean {
			fail("the manifest contains a value the requirements asked to keep out")
		}
	}
	return checks, failures
}

func manifestKinds(yaml string) map[manifest.Kind]bool {
	out := map[manifest.Kind]bool{}
	resources, err := manifest.Parse(strings.NewReader(yaml))
	if err != nil {
		return out
	}
	for _, r := range resources {
		out[r.Kind] = true
	}
	return out
}

// evalSession offers no MCP tools: the evaluation project is empty.
type evalSession struct{}

func (evalSession) Tools() []llm.ToolDefinition { return nil }
func (evalSession) Close() error                { return nil }
func (evalSession) Run(context.Context, string, json.RawMessage) (string, error) {
	return "", errors.New("this tool is not available in the evaluation")
}

type evalLookup struct{}

func (evalLookup) Projects(context.Context) ([]*projectv1.Project, error) {
	return []*projectv1.Project{{ProjectId: evalProjectID, Name: "eval"}}, nil
}

func (evalLookup) Environments(context.Context, string) ([]*projectv1.Environment, error) {
	return nil, nil
}

type evalFinder struct{}

func (evalFinder) Find(context.Context, manifest.Resolved, map[string]string) (proto.Message, error) {
	return nil, nil
}

// CurrentRelease: an empty project has no release, like a fresh Application.
func (evalFinder) CurrentRelease(context.Context, manifest.Resolved, string) (*manifest.CurrentRelease, error) {
	return nil, nil
}

type evalBackends struct{}

func (evalBackends) ForToken(context.Context, string) (manifest.Lookup, manifest.Finder, func(), error) {
	return evalLookup{}, evalFinder{}, func() {}, nil
}

// runEvalCase runs the design loop once and scores it. A run that errors
// scores zero on every check the case asks for.
func runEvalCase(ctx context.Context, client llm.Client, model string, c evalCase, run int) evalOutcome {
	out := evalOutcome{CaseID: c.ID, Run: run, Checks: failedChecks(c)}
	ctx, cancel := context.WithTimeout(ctx, evalCaseTimeout)
	defer cancel()

	checker := NewManifestChecker(evalBackends{})
	box := newDesignToolbox(evalSession{}, checker, "eval-token", evalProjectID, "")
	cfg := designAgentConfig(client, model, evalProjectID, "", box)
	cfg.Runner = traceRunner{inner: box, caseID: c.ID, run: run}
	res, err := agent.Run(ctx, cfg, []llm.Message{{Role: llm.RoleUser, Text: c.Requirements}})
	if err != nil {
		out.Err = err.Error()
		return out
	}
	out.Steps, out.Tokens = res.Steps, res.Usage.Total()

	designer := NewDesigner(DesignerDeps{Validator: checker})
	resp, err := designer.finalize(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), "eval-token", evalProjectID, "", res.Text)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	out.Checks, out.Failures = judgeDesign(c, resp)
	if resp.GetManifestYaml() == "" || len(out.Failures) > 0 {
		out.StopReason = string(res.StopReason)
		out.Answer = res.Text
		if len(out.Answer) > evalAnswerKeepBytes {
			out.Answer = out.Answer[:evalAnswerKeepBytes]
		}
	}
	return out
}

// failedChecks is the score of a run that produced nothing: every check the
// case asks for, false.
func failedChecks(c evalCase) map[string]bool {
	checks, _ := judgeDesign(c, &aiv1.DesignArchitectureResult{})
	for k := range checks {
		checks[k] = false
	}
	return checks
}

// Rate-limit handling for the live run. A free-tier key allows a few requests a
// minute, and a design run makes several, so calls are spaced out and a 429 is
// retried after a pause instead of being scored as a bad design.
const (
	evalRateLimitWait     = 25 * time.Second
	evalRateLimitAttempts = 6
)

type pacedClient struct {
	inner    llm.Client
	interval time.Duration

	mu   sync.Mutex
	last time.Time
}

func (p *pacedClient) pace(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if wait := p.interval - time.Since(p.last); wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	p.last = time.Now()
	return nil
}

func (p *pacedClient) Complete(ctx context.Context, req llm.Request) (*llm.Response, error) {
	var lastErr error
	for range evalRateLimitAttempts {
		if err := p.pace(ctx); err != nil {
			return nil, err
		}
		resp, err := p.inner.Complete(ctx, req)
		if llm.KindOf(err) != llm.KindRateLimit {
			return resp, err
		}
		lastErr = err
		select {
		case <-time.After(evalRateLimitWait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, lastErr
}

func (p *pacedClient) Stream(ctx context.Context, req llm.Request, _ func(string) error) (*llm.Response, error) {
	return p.Complete(ctx, req)
}

// rate is the share of runs that passed a check, over the runs that asked for it.
type rate struct{ Pass, Total int }

func (r rate) String() string {
	if r.Total == 0 {
		return "-"
	}
	return fmt.Sprintf("%d/%d (%d%%)", r.Pass, r.Total, 100*r.Pass/r.Total)
}

func (r rate) Percent() float64 {
	if r.Total == 0 {
		return 0
	}
	return 100 * float64(r.Pass) / float64(r.Total)
}

// summarize scores the runs that completed. A run that errored (a rate limit, a
// timeout) says nothing about the design, so it is counted apart, not as a failure.
func (rep evalReport) summarize() (rates map[string]rate, meanSteps, meanTokens float64) {
	rates = map[string]rate{}
	var steps, tokens, done int
	for _, o := range rep.Runs {
		if o.Err != "" {
			continue
		}
		done++
		steps += o.Steps
		tokens += o.Tokens
		for name, ok := range o.Checks {
			r := rates[name]
			r.Total++
			if ok {
				r.Pass++
			}
			rates[name] = r
		}
	}
	if done > 0 {
		meanSteps, meanTokens = float64(steps)/float64(done), float64(tokens)/float64(done)
	}
	return rates, meanSteps, meanTokens
}

func (rep evalReport) errored() int {
	n := 0
	for _, o := range rep.Runs {
		if o.Err != "" {
			n++
		}
	}
	return n
}

func (rep evalReport) String() string {
	rates, steps, tokens := rep.summarize()
	var b strings.Builder
	fmt.Fprintf(&b, "label=%s model=%s runs=%d errored=%d (excluded)\n", rep.Label, rep.Model, len(rep.Runs), rep.errored())
	for _, name := range sortedKeys(rates) {
		fmt.Fprintf(&b, "  %-12s %s\n", name, rates[name])
	}
	fmt.Fprintf(&b, "  mean steps %.1f, mean tokens %.0f\n", steps, tokens)
	return b.String()
}

// compareEvalReports prints both reports' rates side by side with the change.
func compareEvalReports(before, after evalReport) string {
	rb, stepsB, tokensB := before.summarize()
	ra, stepsA, tokensA := after.summarize()
	names := map[string]bool{}
	for k := range rb {
		names[k] = true
	}
	for k := range ra {
		names[k] = true
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%-14s %-18s %-18s %s\n", "check", before.Label, after.Label, "change")
	for _, name := range sortedKeys(names) {
		fmt.Fprintf(&b, "%-14s %-18s %-18s %+.0fpt\n", name, rb[name], ra[name], ra[name].Percent()-rb[name].Percent())
	}
	fmt.Fprintf(&b, "%-14s %-18.1f %-18.1f %+.1f\n", "mean steps", stepsB, stepsA, stepsA-stepsB)
	fmt.Fprintf(&b, "%-14s %-18.0f %-18.0f %+.0f\n", "mean tokens", tokensB, tokensA, tokensA-tokensB)
	fmt.Fprintf(&b, "%-14s %-18d %-18d\n", "errored runs", before.errored(), after.errored())
	return b.String()
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func filterEvalCases(filter string) []evalCase {
	return filterCases(evalCases, filter)
}

func filterCases(cases []evalCase, filter string) []evalCase {
	if filter == "" {
		return cases
	}
	want := map[string]bool{}
	for id := range strings.SplitSeq(filter, ",") {
		want[strings.TrimSpace(id)] = true
	}
	var out []evalCase
	for _, c := range cases {
		if want[c.ID] {
			out = append(out, c)
		}
	}
	return out
}

func readEvalReport(t *testing.T, path string) evalReport {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var rep evalReport
	require.NoError(t, json.Unmarshal(raw, &rep))
	return rep
}

// runEvalCases runs every case runs times, at most parallel at once. Outcomes
// keep the order of cases and runs whatever the order they finish in.
func runEvalCases(t *testing.T, client llm.Client, model string, cases []evalCase, runs, parallel int) []evalOutcome {
	t.Helper()
	out := make([]evalOutcome, len(cases)*runs)
	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for ci, c := range cases {
		for i := 1; i <= runs; i++ {
			wg.Add(1)
			sem <- struct{}{}
			go func(slot int, c evalCase, run int) {
				defer wg.Done()
				defer func() { <-sem }()
				o := runEvalCase(context.Background(), client, model, c, run)
				out[slot] = o
				t.Logf("%-24s run %d: %v steps=%d tokens=%d err=%q %v", c.ID, run, o.Checks, o.Steps, o.Tokens, o.Err, o.Failures)
			}(ci*runs+i-1, c, i)
		}
	}
	wg.Wait()
	return out
}

// TestDesignEval_Live runs the evaluation against a real model. It is skipped
// unless AI_DESIGN_EVAL_API_KEY is set, so CI never spends tokens.
func TestDesignEval_Live(t *testing.T) {
	apiKey := os.Getenv("AI_DESIGN_EVAL_API_KEY")
	if apiKey == "" {
		t.Skip("AI_DESIGN_EVAL_API_KEY is not set")
	}
	model := os.Getenv("AI_DESIGN_EVAL_MODEL")
	require.NotEmpty(t, model, "AI_DESIGN_EVAL_MODEL is required")
	provider := os.Getenv("AI_DESIGN_EVAL_PROVIDER")
	if provider == "" {
		provider = llm.ProviderOpenAICompatible
	}
	client, err := llm.New(provider, llm.Config{BaseURL: os.Getenv("AI_DESIGN_EVAL_BASE_URL"), APIKey: apiKey})
	require.NoError(t, err)
	interval := time.Duration(0)
	if v := os.Getenv("AI_DESIGN_EVAL_MIN_INTERVAL_SECONDS"); v != "" {
		secs, err := strconv.Atoi(v)
		require.NoError(t, err)
		interval = time.Duration(secs) * time.Second
	}
	client = &pacedClient{inner: client, interval: interval}
	runs := evalDefaultRuns
	if v := os.Getenv("AI_DESIGN_EVAL_REPEAT"); v != "" {
		runs, err = strconv.Atoi(v)
		require.NoError(t, err)
	}

	parallel := 1
	if v := os.Getenv("AI_DESIGN_EVAL_PARALLEL"); v != "" {
		parallel, err = strconv.Atoi(v)
		require.NoError(t, err)
		require.Positive(t, parallel, "AI_DESIGN_EVAL_PARALLEL must be at least 1")
	}

	set, err := evalCasesFor(os.Getenv("AI_DESIGN_EVAL_SET"))
	require.NoError(t, err)
	cases := filterCases(set, os.Getenv("AI_DESIGN_EVAL_CASES"))

	rep := evalReport{Label: os.Getenv("AI_DESIGN_EVAL_LABEL"), Model: model, At: time.Now().UTC()}
	rep.Runs = runEvalCases(t, client, model, cases, runs, parallel)
	t.Log("\n" + rep.String())
	if out := os.Getenv("AI_DESIGN_EVAL_OUT"); out != "" {
		require.True(t, filepath.IsAbs(out), "AI_DESIGN_EVAL_OUT must be an absolute path (go test runs in the package directory)")
		raw, err := json.MarshalIndent(rep, "", "  ")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(out, raw, 0o600))
	}
}

// TestDesignEval_Compare prints two saved reports side by side.
func TestDesignEval_Compare(t *testing.T) {
	paths := os.Getenv("AI_DESIGN_EVAL_COMPARE")
	if paths == "" {
		t.Skip("AI_DESIGN_EVAL_COMPARE is not set")
	}
	parts := strings.Split(paths, ",")
	require.Len(t, parts, 2, "AI_DESIGN_EVAL_COMPARE is <before.json>,<after.json>")
	t.Log("\n" + compareEvalReports(readEvalReport(t, parts[0]), readEvalReport(t, parts[1])))
}

// traceRunner logs every tool call and result to the file named by
// AI_DESIGN_EVAL_TRACE (append, one block per call), to see why a run loops.
type traceRunner struct {
	inner  agent.ToolRunner
	caseID string
	run    int
}

var traceMu sync.Mutex

func (r traceRunner) Run(ctx context.Context, name string, args json.RawMessage) (string, error) {
	out, err := r.inner.Run(ctx, name, args)
	if path := os.Getenv("AI_DESIGN_EVAL_TRACE"); path != "" {
		traceMu.Lock()
		defer traceMu.Unlock()
		if f, ferr := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); ferr == nil {
			fmt.Fprintf(f, "=== %s#%d %s\nARGS %s\nOUT %s\nERR %v\n", r.caseID, r.run, name, args, out, err)
			_ = f.Close()
		}
	}
	return out, err
}
