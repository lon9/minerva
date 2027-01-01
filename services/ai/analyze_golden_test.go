package ai_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/llm"
)

// goldenCase is a typical failure: what the tools return, and the analysis the
// model gives. Every evidence excerpt must be a line the tools really returned.
type goldenCase struct {
	name     string
	tool     string
	output   string
	analysis string
	excerpts []string
}

var goldenCases = []goldenCase{
	{
		name: "build error",
		tool: "build_get_build_logs",
		output: "Step 4/7 : RUN go build ./...\n" +
			"./main.go:12:2: undefined: handler.New\n" +
			"error: failed to solve: process \"/bin/sh -c go build ./...\" did not complete successfully: exit code: 1",
		analysis: `{"summary":"The build failed to compile.","probable_cause":"main.go references handler.New which does not exist.",` +
			`"evidence":[{"source":"build_get_build_logs","excerpt":"./main.go:12:2: undefined: handler.New"}],"suggestions":["Define handler.New or fix the call."]}`,
		excerpts: []string{"./main.go:12:2: undefined: handler.New"},
	},
	{
		name:   "image pull failure",
		tool:   "release_get_release",
		output: `{"phase":"ProgressDeadlineExceeded","conditions":[{"type":"Ready","reason":"ImagePullFailed","message":"failed to pull image registry.example.com/app:v9: not found"}]}`,
		analysis: `{"summary":"The image could not be pulled.","probable_cause":"Tag v9 does not exist.",` +
			`"evidence":[{"source":"release_get_release","excerpt":"failed to pull image registry.example.com/app:v9: not found"}],"suggestions":["Push the tag or fix the reference."]}`,
		excerpts: []string{"failed to pull image registry.example.com/app:v9: not found"},
	},
	{
		name: "startup crash",
		tool: "workload_observability_query_workload_logs",
		output: "2026-10-31T10:00:01Z listening on :8080\n" +
			"2026-10-31T10:00:02Z panic: DATABASE_URL is not set\n" +
			"2026-10-31T10:00:02Z exit status 2",
		analysis: `{"summary":"The app crashes at startup.","probable_cause":"DATABASE_URL is missing.",` +
			`"evidence":[{"source":"workload_observability_query_workload_logs","excerpt":"panic: DATABASE_URL is not set"}],"suggestions":["Set DATABASE_URL."]}`,
		excerpts: []string{"panic: DATABASE_URL is not set"},
	},
	{
		name:   "resource shortage",
		tool:   "release_get_release",
		output: `{"phase":"RollingOut","conditions":[{"type":"Ready","reason":"OutOfMemory","message":"container app was OOMKilled (limit 128Mi)"}]}`,
		analysis: `{"summary":"The container ran out of memory.","probable_cause":"The 128Mi limit is too low.",` +
			`"evidence":[{"source":"release_get_release","excerpt":"container app was OOMKilled (limit 128Mi)"}],"suggestions":["Raise the memory limit."]}`,
		excerpts: []string{"container app was OOMKilled (limit 128Mi)"},
	},
}

func (a *analyzeFixture) script(tool, output, analysis string) {
	a.connector.session.outputs = map[string]string{tool: output}
	a.connector.session.tools = []llm.ToolDefinition{{Name: tool}}
	a.llm.responses = []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "c1", Name: tool, Arguments: json.RawMessage(`{}`)}}},
		{Text: analysis},
	}
}

func TestAnalyzeFailure_GoldenCasesCiteRealLogLines(t *testing.T) {
	for _, tc := range goldenCases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			a := newAnalyzeFixture(t, []string{"ai.models.use"})
			a.seedCredential(t)
			a.script(tc.tool, tc.output, tc.analysis)

			// Act
			resp, err := a.analyze(t, a.releaseTarget(), "tok")

			// Assert
			require.NoError(t, err)
			require.Len(t, resp.GetEvidence(), len(tc.excerpts))
			for i, want := range tc.excerpts {
				require.Equal(t, want, resp.GetEvidence()[i].GetExcerpt())
				require.Contains(t, tc.output, resp.GetEvidence()[i].GetExcerpt())
			}
		})
	}
}

func TestAnalyzeFailure_DropsEvidenceNotFoundInToolResults(t *testing.T) {
	a := newAnalyzeFixture(t, []string{"ai.models.use"})
	a.seedCredential(t)
	a.script("workload_observability_query_workload_logs",
		"panic: DATABASE_URL is not set\nexit status 2",
		`{"summary":"s","probable_cause":"c","evidence":[`+
			`{"source":"workload_observability_query_workload_logs","excerpt":"panic: DATABASE_URL is not set"},`+
			`{"source":"workload_observability_query_workload_logs","excerpt":"fatal: invented line that was never logged"}],"suggestions":[]}`)

	resp, err := a.analyze(t, a.releaseTarget(), "tok")

	require.NoError(t, err)
	require.Len(t, resp.GetEvidence(), 1)
	require.Equal(t, "panic: DATABASE_URL is not set", resp.GetEvidence()[0].GetExcerpt())
}

func TestAnalyzeFailure_EvidenceMatchIgnoresWhitespaceDifferences(t *testing.T) {
	a := newAnalyzeFixture(t, []string{"ai.models.use"})
	a.seedCredential(t)
	a.script("build_get_build_logs", "error:   cannot\tfind   module\n",
		`{"summary":"s","probable_cause":"c","evidence":[{"source":"build_get_build_logs","excerpt":"error: cannot find module"}],"suggestions":[]}`)

	resp, err := a.analyze(t, a.releaseTarget(), "tok")

	require.NoError(t, err)
	require.Len(t, resp.GetEvidence(), 1)
}

func TestAnalyzeFailure_EvidenceMatchesMaskedToolResults(t *testing.T) {
	// The model only ever sees masked text, so it quotes the masked form.
	a := newAnalyzeFixture(t, []string{"ai.models.use"})
	a.seedCredential(t)
	a.script("workload_observability_query_workload_logs", "connect failed password=hunter2hunter2 host=db",
		`{"summary":"s","probable_cause":"c","evidence":[{"source":"workload_observability_query_workload_logs","excerpt":"connect failed password=[REDACTED:secret] host=db"}],"suggestions":[]}`)

	resp, err := a.analyze(t, a.releaseTarget(), "tok")

	require.NoError(t, err)
	require.Len(t, resp.GetEvidence(), 1)
	require.NotContains(t, resp.GetEvidence()[0].GetExcerpt(), "hunter2hunter2")
}

func TestAnalyzeFailure_NoToolCallsMeansNoEvidence(t *testing.T) {
	a := newAnalyzeFixture(t, []string{"ai.models.use"})
	a.seedCredential(t)
	a.llm.responses = []*llm.Response{{Text: `{"summary":"s","probable_cause":"c","evidence":[{"source":"x","excerpt":"anything"}],"suggestions":[]}`}}

	resp, err := a.analyze(t, a.releaseTarget(), "tok")

	require.NoError(t, err)
	require.Empty(t, resp.GetEvidence())
}
