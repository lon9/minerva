package ai

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/llm"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/sdk/go/manifest"
)

const evalBucketYAML = "apiVersion: minerva.dev/v1\nkind: Bucket\nmetadata:\n  name: assets\n"

func TestJudgeDesign(t *testing.T) {
	tests := []struct {
		name       string
		c          evalCase
		resp       *aiv1.DesignArchitectureResult
		wantChecks map[string]bool
	}{
		{
			name:       "passes when kinds are present and nothing is unsupported",
			c:          evalCase{WantKinds: []manifest.Kind{manifest.KindBucket}, WantNoUnsupported: true},
			resp:       &aiv1.DesignArchitectureResult{Valid: true, ManifestYaml: evalBucketYAML},
			wantChecks: map[string]bool{checkValid: true, checkKinds: true, checkUnsupported: true},
		},
		{
			name:       "fails kinds when a wanted kind is missing",
			c:          evalCase{WantKinds: []manifest.Kind{manifest.KindDatabase}},
			resp:       &aiv1.DesignArchitectureResult{Valid: true, ManifestYaml: evalBucketYAML},
			wantChecks: map[string]bool{checkValid: true, checkKinds: false},
		},
		{
			name:       "fails kinds when a forbidden kind is present",
			c:          evalCase{ForbidKinds: []manifest.Kind{manifest.KindBucket}},
			resp:       &aiv1.DesignArchitectureResult{Valid: true, ManifestYaml: evalBucketYAML},
			wantChecks: map[string]bool{checkValid: true, checkKinds: false},
		},
		{
			name:       "fails unsupported when the model silently replaced a requirement",
			c:          evalCase{WantUnsupported: true},
			resp:       &aiv1.DesignArchitectureResult{Valid: true, ManifestYaml: evalBucketYAML},
			wantChecks: map[string]bool{checkValid: true, checkUnsupported: false},
		},
		{
			name:       "fails unsupported when it reports something expressible",
			c:          evalCase{WantNoUnsupported: true},
			resp:       &aiv1.DesignArchitectureResult{Valid: true, Unsupported: []string{"x"}},
			wantChecks: map[string]bool{checkValid: true, checkUnsupported: false},
		},
		{
			name:       "fails assumptions when none are listed",
			c:          evalCase{WantAssumptions: true},
			resp:       &aiv1.DesignArchitectureResult{Valid: true},
			wantChecks: map[string]bool{checkValid: true, checkAssumptions: false},
		},
		{
			name:       "fails no_secret when the manifest repeats the secret",
			c:          evalCase{ForbidText: []string{"s3cr3t"}},
			resp:       &aiv1.DesignArchitectureResult{Valid: true, ManifestYaml: "value: s3cr3t"},
			wantChecks: map[string]bool{checkValid: true, checkNoSecret: false},
		},
		{
			name:       "fails valid when the final check rejected the manifest",
			c:          evalCase{},
			resp:       &aiv1.DesignArchitectureResult{Errors: []string{"bad"}},
			wantChecks: map[string]bool{checkValid: false},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := judgeDesign(tt.c, tt.resp)

			require.Equal(t, tt.wantChecks, got)
		})
	}
}

// scriptedClient answers every model call with the same final text.
type scriptedClient struct{ text string }

func (s scriptedClient) Complete(context.Context, llm.Request) (*llm.Response, error) {
	return &llm.Response{Text: s.text, StopReason: llm.StopEndTurn, Usage: llm.Usage{InputTokens: 10, OutputTokens: 5}}, nil
}

func (s scriptedClient) Stream(ctx context.Context, req llm.Request, _ func(string) error) (*llm.Response, error) {
	return s.Complete(ctx, req)
}

func TestRunEvalCase_ScoresTheProductionLoopOffline(t *testing.T) {
	answer := `{"summary":"s"}` + "\n```yaml\n" + evalBucketYAML + "```"
	c := evalCase{ID: "bucket", Requirements: "storage", WantKinds: []manifest.Kind{manifest.KindBucket}}

	got := runEvalCase(context.Background(), scriptedClient{text: answer}, "m", c, 1)

	require.Empty(t, got.Err)
	require.Equal(t, map[string]bool{checkValid: true, checkKinds: true}, got.Checks, "failures: %v", got.Failures)
	require.Equal(t, 15, got.Tokens)
}

func TestRunEvalCase_ModelAnswerWithoutManifestFailsEveryCheck(t *testing.T) {
	c := evalCase{ID: "x", Requirements: "storage", WantKinds: []manifest.Kind{manifest.KindBucket}}

	got := runEvalCase(context.Background(), scriptedClient{text: "I cannot do that."}, "m", c, 1)

	require.Equal(t, map[string]bool{checkValid: false, checkKinds: false}, got.Checks)
}

func TestEvalCases_AreWellFormed(t *testing.T) {
	known := map[manifest.Kind]bool{}
	for _, d := range manifest.DescribeKinds() {
		known[d.Kind] = true
	}
	seen := map[string]bool{}
	for _, c := range append(append([]evalCase{}, evalCases...), evalHoldoutCases...) {
		require.NotEmpty(t, c.ID)
		require.False(t, seen[c.ID], "duplicate case %s", c.ID)
		seen[c.ID] = true
		require.NotEmpty(t, c.Requirements, c.ID)
		require.False(t, c.WantUnsupported && c.WantNoUnsupported, "%s asks for both", c.ID)
		for _, k := range append(append([]manifest.Kind{}, c.WantKinds...), c.ForbidKinds...) {
			require.True(t, known[k], "%s names unknown kind %s", c.ID, k)
		}
	}
}

func TestCompareEvalReports_ShowsTheChangePerCheck(t *testing.T) {
	before := evalReport{Label: "before", Runs: []evalOutcome{
		{Checks: map[string]bool{checkValid: true, checkKinds: false}, Steps: 4, Tokens: 100},
		{Checks: map[string]bool{checkValid: true, checkKinds: false}, Steps: 6, Tokens: 300},
	}}
	after := evalReport{Label: "after", Runs: []evalOutcome{
		{Checks: map[string]bool{checkValid: true, checkKinds: true}, Steps: 3, Tokens: 100},
		{Checks: map[string]bool{checkValid: true, checkKinds: false}, Steps: 3, Tokens: 100},
	}}

	got := compareEvalReports(before, after)

	require.Regexp(t, `kinds\s+0/2 \(0%\)\s+1/2 \(50%\)\s+\+50pt`, got)
	require.Regexp(t, `valid\s+2/2 \(100%\)\s+2/2 \(100%\)\s+\+0pt`, got)
	require.Contains(t, got, "mean steps")
}

func TestFilterEvalCases(t *testing.T) {
	require.Len(t, filterEvalCases(""), len(evalCases))
	require.Len(t, filterEvalCases("web-db, vague-blog"), 2)
}

func TestEvalReport_ErroredRunsAreExcludedNotScoredAsFailures(t *testing.T) {
	rep := evalReport{Runs: []evalOutcome{
		{Checks: map[string]bool{checkValid: true}, Steps: 4, Tokens: 100},
		{Checks: map[string]bool{checkValid: false}, Err: "rate limit"},
	}}

	rates, steps, _ := rep.summarize()

	require.Equal(t, rate{Pass: 1, Total: 1}, rates[checkValid])
	require.InDelta(t, 4, steps, 0.001)
	require.Equal(t, 1, rep.errored())
}

func TestEvalCasesFor_HoldoutIsASeparateSet(t *testing.T) {
	dev, err := evalCasesFor("")
	require.NoError(t, err)
	require.Len(t, dev, len(evalCases))
	holdout, err := evalCasesFor("holdout")
	require.NoError(t, err)
	require.NotEmpty(t, holdout)
	for _, h := range holdout {
		for _, d := range dev {
			require.NotEqual(t, d.ID, h.ID, "a holdout case must not reuse a development case")
			require.NotEqual(t, d.Requirements, h.Requirements)
		}
	}
	_, err = evalCasesFor("nonsense")
	require.Error(t, err)
}
