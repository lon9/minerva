package config

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"
)

func validEnv() map[string]string {
	return map[string]string{
		"MINERVA_API_URL":        "http://traefik.traefik.svc:80",
		"MINERVA_PROJECT_ID":     "p1",
		"MINERVA_ENVIRONMENT_ID": "e1",
		"VOLUME_NAME":            "repo",
		"WORKSPACE_IMAGE":        "registry/p1/git@sha256:abc",
		"LLM_BASE_URL":           "https://llm.example.com/v1",
		"LLM_MODEL":              "qwen-plus",
		"LLM_API_KEY":            "sk-llm-secret",
		"GITHUB_REPOSITORY":      "owner/repo",
		"GITHUB_TOKEN":           "github_pat_secret",
		"DATABASE_URL":           "postgresql://app:db-secret@db:5432/app",
		"DATABASE_CA_CERT":       "pem",
	}
}

func lookup(env map[string]string) func(string) string {
	return func(k string) string { return env[k] }
}

func TestLoadAppliesDefaults(t *testing.T) {
	c, err := Load(lookup(validEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Port != "8080" || c.VolumeDir != "/repo" || c.VolumeName != "repo" || c.WorkspacePlan != "small" || c.Retention != 90*24*time.Hour {
		t.Errorf("Port, VolumeDir = %q, %q", c.Port, c.VolumeDir)
	}
}

func TestLoadReportsEveryMissingVariable(t *testing.T) {
	_, err := Load(lookup(map[string]string{}))
	if err == nil {
		t.Fatal("want error")
	}
	for name := range validEnv() {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not name %s: %v", name, err)
		}
	}
}

func TestLoadRejectsBadValues(t *testing.T) {
	cases := map[string][2]string{
		"plain http LLM":     {"LLM_BASE_URL", "http://llm.example.com/v1"},
		"no host":            {"LLM_BASE_URL", "https:///v1"},
		"userinfo":           {"LLM_BASE_URL", "https://user:pw@llm.example.com"},
		"repository URL":     {"GITHUB_REPOSITORY", "https://github.com/owner/repo"},
		"repository dotdot":  {"GITHUB_REPOSITORY", "owner/.."},
		"relative directory": {"VOLUME_DIR", "repo"},
		"non-numeric port":   {"PORT", "http"},
		"database scheme":    {"DATABASE_URL", "mysql://db/app"},
		"no retention":       {"WORK_RETENTION_DAYS", "0"},
		"unknown plan":       {"WORKSPACE_PLAN", "huge"},
		"sign-off name only": {"COMMIT_SIGNOFF", "Someone"},
		"sign-off address":   {"COMMIT_SIGNOFF", "<a@example.com>"},
		"sign-off two lines": {"COMMIT_SIGNOFF", "A\nCo-authored-by: B <a@example.com>"},
		"sign-off separator": {"COMMIT_SIGNOFF", "A\u2028B <a@example.com>"},
		"sign-off hidden":    {"COMMIT_SIGNOFF", "A\u202e <a@example.com>"},
		"sign-off trailing":  {"COMMIT_SIGNOFF", "A <a@example.com> x"},
	}
	for name, kv := range cases {
		t.Run(name, func(t *testing.T) {
			env := validEnv()
			env[kv[0]] = kv[1]
			_, err := Load(lookup(env))
			if err == nil || !strings.Contains(err.Error(), kv[0]) {
				t.Errorf("err = %v, want one naming %s", err, kv[0])
			}
		})
	}
}

func TestSecretsAreNotPrinted(t *testing.T) {
	c, err := Load(lookup(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	out := fmt.Sprintf("%v %+v %#v %s", c, c, c, c.LLMAPIKey)
	for _, secret := range []string{"sk-llm-secret", "github_pat_secret", "db-secret"} {
		if strings.Contains(out, secret) {
			t.Errorf("output contains %q", secret)
		}
	}
	if got := c.Redact("token github_pat_secret and sk-llm-secret"); strings.Contains(got, "secret") {
		t.Errorf("Redact = %q", got)
	}
}

func TestLoadReadsTheLimitsOfARun(t *testing.T) {
	c, err := Load(lookup(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if c.DailyWorks != 10 || c.DailyTokens != 10_000_000 {
		t.Errorf("daily = %d, %d", c.DailyWorks, c.DailyTokens)
	}
	if c.MaxSteps != 50 || c.MaxTokens != 1_000_000 || c.MaxDuration != 45*time.Minute {
		t.Errorf("defaults = %d, %d, %s", c.MaxSteps, c.MaxTokens, c.MaxDuration)
	}

	env := validEnv()
	env["AGENT_MAX_STEPS"], env["AGENT_MAX_TOKENS"], env["AGENT_MAX_DURATION"] = "7", "8000", "90s"
	env["DAILY_MAX_WORKS"], env["DAILY_MAX_TOKENS"] = "3", "8000"
	if c, err = Load(lookup(env)); err != nil {
		t.Fatal(err)
	}
	if c.DailyWorks != 3 || c.DailyTokens != 8000 {
		t.Errorf("daily = %d, %d", c.DailyWorks, c.DailyTokens)
	}
	if c.MaxSteps != 7 || c.MaxTokens != 8000 || c.MaxDuration != 90*time.Second {
		t.Errorf("limits = %d, %d, %s", c.MaxSteps, c.MaxTokens, c.MaxDuration)
	}
}

// A run must end well before the workspace's time limit removes what it works in.
func TestLoadRejectsBadLimits(t *testing.T) {
	for name, kv := range map[string][2]string{
		"no steps":            {"AGENT_MAX_STEPS", "0"},
		"too many steps":      {"AGENT_MAX_STEPS", "501"},
		"tokens not a number": {"AGENT_MAX_TOKENS", "many"},
		"no tokens":           {"AGENT_MAX_TOKENS", "-1"},
		"too long":            {"AGENT_MAX_DURATION", "51m"},
		"too short":           {"AGENT_MAX_DURATION", "1s"},
		"no unit":             {"AGENT_MAX_DURATION", "45"},
		"no work a day":       {"DAILY_MAX_WORKS", "0"},
		"no tokens a day":     {"DAILY_MAX_TOKENS", "0"},
		"never enough a day":  {"DAILY_MAX_TOKENS", "999999"},
	} {
		t.Run(name, func(t *testing.T) {
			env := validEnv()
			env[kv[0]] = kv[1]
			if _, err := Load(lookup(env)); err == nil || !strings.Contains(err.Error(), kv[0]) {
				t.Errorf("err = %v, want one naming %s", err, kv[0])
			}
		})
	}
}

// git sends the token in this form.
func TestRedactRemovesTheEncodedToken(t *testing.T) {
	c, err := Load(lookup(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:github_pat_secret"))
	if got := c.Redact("Authorization: Basic " + encoded); strings.Contains(got, encoded) {
		t.Errorf("Redact = %q", got)
	}
}

func claudeEnv() map[string]string {
	env := validEnv()
	delete(env, "LLM_BASE_URL")
	delete(env, "LLM_API_KEY")
	env["AGENT_ENGINE"], env["CLAUDE_CODE_OAUTH_TOKEN"] = "claude", "oauth-secret"
	return env
}

func TestLoadChoosesTheEngine(t *testing.T) {
	c, err := Load(lookup(validEnv()))
	if err != nil || c.Engine != EngineOpenAI {
		t.Errorf("Engine = %q, err = %v", c.Engine, err)
	}

	c, err = Load(lookup(claudeEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if c.Engine != EngineClaude || c.ClaudeCredentialName != "CLAUDE_CODE_OAUTH_TOKEN" || c.ClaudeCredential.Reveal() != "oauth-secret" {
		t.Errorf("Engine, credential = %q, %q", c.Engine, c.ClaudeCredentialName)
	}
	if got := c.Redact("a oauth-secret b"); strings.Contains(got, "oauth-secret") {
		t.Errorf("Redact = %q", got)
	}

	if c.MaxTokens != 5_000_000 {
		t.Errorf("MaxTokens = %d", c.MaxTokens)
	}

	env := claudeEnv()
	delete(env, "CLAUDE_CODE_OAUTH_TOKEN")
	env["ANTHROPIC_API_KEY"] = "api-secret"
	if c, err = Load(lookup(env)); err != nil || c.ClaudeCredentialName != "ANTHROPIC_API_KEY" {
		t.Errorf("credential = %q, err = %v", c.ClaudeCredentialName, err)
	}
}

// With both, the program would take the API key, and the cost would come as a surprise.
func TestLoadRejectsABadEngine(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(env map[string]string)
		want   string
	}{
		"unknown":       {func(env map[string]string) { env["AGENT_ENGINE"] = "other" }, "AGENT_ENGINE"},
		"no credential": {func(env map[string]string) { delete(env, "CLAUDE_CODE_OAUTH_TOKEN") }, "CLAUDE_CODE_OAUTH_TOKEN"},
		"both":          {func(env map[string]string) { env["ANTHROPIC_API_KEY"] = "api-secret" }, "ANTHROPIC_API_KEY"},
		"no model":      {func(env map[string]string) { delete(env, "LLM_MODEL") }, "LLM_MODEL"},
	} {
		t.Run(name, func(t *testing.T) {
			env := claudeEnv()
			tc.change(env)
			_, err := Load(lookup(env))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one naming %s", err, tc.want)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("the error shows a value: %v", err)
			}
		})
	}
}

func TestLoadReadsTheIssueLabel(t *testing.T) {
	for label, ok := range map[string]bool{"": true, "agent": true, "good first issue": true, "担当: agent": true, "a,b": false, "a\nb": false, strings.Repeat("x", 51): false} {
		env := validEnv()
		env["GITHUB_ISSUE_LABEL"] = label
		c, err := Load(lookup(env))
		if (err == nil) != ok || ok && c.IssueLabel != label || !ok && !strings.Contains(err.Error(), "GITHUB_ISSUE_LABEL") {
			t.Errorf("%q: label = %q, err = %v", label, c.IssueLabel, err)
		}
	}
}

func TestLoadReadsTheSignoff(t *testing.T) {
	env := validEnv()
	if c, err := Load(lookup(env)); err != nil || c.CommitSignoff != "" {
		t.Errorf("without: %q, err = %v", c.CommitSignoff, err)
	}
	env["COMMIT_SIGNOFF"] = "Ana María O'Neil <ana+bot@example.com>"
	if c, err := Load(lookup(env)); err != nil || c.CommitSignoff != env["COMMIT_SIGNOFF"] {
		t.Errorf("with: %q, err = %v", c.CommitSignoff, err)
	}
}

func TestLoadReadsHowToSignInToGitHub(t *testing.T) {
	for name, c := range map[string]struct {
		token, id, key string
		says           string
	}{
		"token":         {token: "t"},
		"app":           {id: "Iv1.ab", key: "pem"},
		"none":          {says: "GITHUB_TOKEN"},
		"both":          {token: "t", id: "1", key: "pem", says: "together"},
		"token and key": {token: "t", key: "pem", says: "together"},
		"no key":        {id: "1", says: "GITHUB_APP_PRIVATE_KEY"},
		"no id":         {key: "pem", says: "GITHUB_APP_ID"},
		"bad id":        {id: "a b", key: "pem", says: "GITHUB_APP_ID"},
	} {
		t.Run(name, func(t *testing.T) {
			env := validEnv()
			env["GITHUB_TOKEN"], env["GITHUB_APP_ID"], env["GITHUB_APP_PRIVATE_KEY"] = c.token, c.id, c.key
			got, err := Load(lookup(env))
			if c.says != "" {
				if err == nil || !strings.Contains(err.Error(), c.says) {
					t.Errorf("err = %v", err)
				}
				return
			}
			if err != nil || got.GitHubAppID != c.id || got.GitHubAppKey.Reveal() != c.key || got.GitHubToken.Reveal() != c.token {
				t.Errorf("config = %+v, err = %v", got, err)
			}
		})
	}
}

// The tokens of a GitHub App are made while the application runs: no setting holds them.
func TestRedactRemovesTokensThatNoSettingHolds(t *testing.T) {
	c := Config{GitHubAppKey: "sentinel-key"}
	token := "ghs_123456_eyJhbGciOi.eyJpc3Mi.c2lnLXNl_-x"
	encoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
	got := c.Redact("a " + token + " b Basic " + encoded + " c sentinel-key d")
	if got != "a [redacted] b Basic [redacted] c [redacted] d" {
		t.Errorf("Redact = %q", got)
	}
	if got := c.Redact(`\n` + token + " TOKEN_" + token + " %3D" + token); got != `\n[redacted] TOKEN_[redacted] %3D[redacted]` {
		t.Errorf("Redact = %q", got)
	}
	if text := "the ghs_ prefix, highs_lower_bound_value"; c.Redact(text) != text {
		t.Errorf("Redact = %q", c.Redact(text))
	}
}

func TestLoadChoosesTheModelThatReviews(t *testing.T) {
	env := validEnv()
	if c, err := Load(lookup(env)); err != nil || c.ReviewModel != "qwen-plus" {
		t.Errorf("model = %q, err = %v", c.ReviewModel, err)
	}
	env["REVIEW_MODEL"] = "another-model"
	if c, err := Load(lookup(env)); err != nil || c.ReviewModel != "another-model" || c.LLMModel != "qwen-plus" {
		t.Errorf("model = %q, err = %v", c.ReviewModel, err)
	}
}

func TestLoadReadsTheModelsContextLimit(t *testing.T) {
	c, err := Load(lookup(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if c.LLMContextTokens != 100_000 {
		t.Errorf("default = %d", c.LLMContextTokens)
	}
	env := validEnv()
	env["LLM_CONTEXT_TOKENS"] = "256000"
	if c, err = Load(lookup(env)); err != nil || c.LLMContextTokens != 256_000 {
		t.Errorf("set = %d, %v", c.LLMContextTokens, err)
	}
	for _, bad := range []string{"0", "31999", "many", "10000001"} {
		env["LLM_CONTEXT_TOKENS"] = bad
		if _, err := Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "LLM_CONTEXT_TOKENS") {
			t.Errorf("%s was accepted: %v", bad, err)
		}
	}
}

func TestLoadChoosesTheModelThatPlans(t *testing.T) {
	env := validEnv()
	if c, err := Load(lookup(env)); err != nil || c.PlanModel != "qwen-plus" {
		t.Errorf("model = %q, err = %v", c.PlanModel, err)
	}
	env["PLAN_MODEL"] = "another-model"
	if c, err := Load(lookup(env)); err != nil || c.PlanModel != "another-model" || c.LLMModel != "qwen-plus" || c.ReviewModel != "qwen-plus" {
		t.Errorf("model = %q, err = %v", c.PlanModel, err)
	}
}

func TestLoadReadsHowMuchWorkRunsAtOnce(t *testing.T) {
	c, err := Load(lookup(validEnv()))
	if err != nil || c.MaxConcurrentWorks != 1 || c.MaxConcurrentUnaskedWorks != 1 {
		t.Errorf("defaults = %d, %d, err = %v", c.MaxConcurrentWorks, c.MaxConcurrentUnaskedWorks, err)
	}

	env := validEnv()
	env["MAX_CONCURRENT_WORKS"], env["MAX_CONCURRENT_UNASKED_WORKS"] = "40", "40"
	c, err = Load(lookup(env))
	if err != nil || c.MaxConcurrentWorks != 40 || c.MaxConcurrentUnaskedWorks != 40 {
		t.Errorf("set = %d, %d, err = %v", c.MaxConcurrentWorks, c.MaxConcurrentUnaskedWorks, err)
	}
}

func TestLoadRejectsBadNumbersOfWorkAtOnce(t *testing.T) {
	for name, numbers := range map[string][2]string{
		"none":                      {"0", ""},
		"not a number":              {"many", ""},
		"none unasked":              {"2", "0"},
		"more unasked than at once": {"2", "3"},
		"unasked alone":             {"", "2"},
	} {
		t.Run(name, func(t *testing.T) {
			env := validEnv()
			env["MAX_CONCURRENT_WORKS"], env["MAX_CONCURRENT_UNASKED_WORKS"] = numbers[0], numbers[1]

			if _, err := Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "MAX_CONCURRENT_") {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestLoadReadsHowManyWorkspacesThereMayBe(t *testing.T) {
	for name, tc := range map[string]struct {
		works, set string
		want       int
	}{
		"one more than the works, if left out": {"", "", 2},
		"it grows with the works":              {"3", "", 4},
		"as few as may be":                     {"2", "3", 3},
		"more than the works need":             {"2", "6", 6},
	} {
		t.Run(name, func(t *testing.T) {
			env := validEnv()
			env["MAX_CONCURRENT_WORKS"], env["MAX_WORKSPACES"] = tc.works, tc.set

			c, err := Load(lookup(env))

			if err != nil || c.MaxWorkspaces != tc.want {
				t.Errorf("MaxWorkspaces = %d, want %d, err = %v", c.MaxWorkspaces, tc.want, err)
			}
		})
	}
}

func TestLoadRejectsWorkspacesTheWorksWouldWaitForEachOtherFor(t *testing.T) {
	for name, numbers := range map[string][2]string{
		"one":            {"", "1"},
		"as many as run": {"3", "3"},
		"not a number":   {"", "many"},
	} {
		t.Run(name, func(t *testing.T) {
			env := validEnv()
			env["MAX_CONCURRENT_WORKS"], env["MAX_WORKSPACES"] = numbers[0], numbers[1]

			if _, err := Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "MAX_WORKSPACES") {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestLoadTakesTheNumberOfWorkOfOneProcess(t *testing.T) {
	env := validEnv()
	env["MAX_CONCURRENT_WORKS"] = "4"
	c, err := Load(lookup(env))
	if err != nil || c.MaxConcurrentWorksPerPod != 4 {
		t.Errorf("unset = %d, err = %v", c.MaxConcurrentWorksPerPod, err)
	}

	env["MAX_CONCURRENT_WORKS_PER_POD"] = "2"
	c, err = Load(lookup(env))
	if err != nil || c.MaxConcurrentWorksPerPod != 2 {
		t.Errorf("set = %d, err = %v", c.MaxConcurrentWorksPerPod, err)
	}

	for _, bad := range []string{"0", "5", "many"} {
		env["MAX_CONCURRENT_WORKS_PER_POD"] = bad
		if _, err := Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "MAX_CONCURRENT_WORKS_PER_POD") {
			t.Errorf("%s: err = %v", bad, err)
		}
	}
}
