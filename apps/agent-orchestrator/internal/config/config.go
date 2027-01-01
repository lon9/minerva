// Package config reads the orchestrator's settings from the environment and validates them at
// startup.
package config

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Secret is a value that must never reach a log: it formats as "[redacted]".
type Secret string

func (Secret) String() string   { return "[redacted]" }
func (Secret) GoString() string { return "[redacted]" }

// Reveal returns the value, for the one place that sends it.
func (s Secret) Reveal() string { return string(s) }

// The limits of one run. maxDuration keeps the agent's part, with the fetching before it and the
// publishing after it, inside the time limit of the workspace.
const (
	defaultMaxSteps = 50
	// What a model takes at once. The default is small enough for most models that are used for code.
	defaultContextTokens = 100_000
	minContextTokens     = 32_000
	maxContextTokens     = 10_000_000
	defaultMaxTokens     = 1_000_000
	// defaultClaudeMaxTokens is higher because the claude engine counts cached input too.
	defaultClaudeMaxTokens = 5_000_000
	defaultMaxDuration     = 45 * time.Minute

	defaultDailyWorks  = 10
	defaultDailyTokens = 10_000_000

	maxDailyWorks  = 1000
	maxDailyTokens = 10_000_000_000

	maxSteps    = 500
	maxTokens   = 100_000_000
	minDuration = time.Minute
	maxDuration = 50 * time.Minute
)

const (
	defaultRetentionDays = 90
	maxRetentionDays     = 3650
)

// The engines that can ask the model.
const (
	// EngineOpenAI is the Application's own loop over an OpenAI-compatible API.
	EngineOpenAI = "openai"
	// EngineClaude runs the claude program, which the image must hold.
	EngineClaude = "claude"

	claudeToken  = "CLAUDE_CODE_OAUTH_TOKEN"
	claudeAPIKey = "ANTHROPIC_API_KEY"
)

// Config is the orchestrator's validated settings.
type Config struct {
	Port string

	// APIURL, ProjectID and EnvironmentID are set by the platform on every Application.
	APIURL        string
	ProjectID     string
	EnvironmentID string

	// VolumeName is the ReadWriteMany Volume shared with workspaces; VolumeDir is where the
	// Application mounts it. A name, not an id, so a manifest can set it.
	VolumeName     string
	VolumeDir      string
	WorkspaceImage string
	// WorkspacePlan is the size of a workspace: small, medium or large.
	WorkspacePlan string

	// Engine is EngineOpenAI or EngineClaude.
	Engine   string
	LLMModel string
	// ReviewModel is the model that reviews changes. It is LLMModel unless another one is set.
	ReviewModel string
	// PlanModel is the model that looks for defects. It is LLMModel unless another one is set.
	PlanModel string

	// LLMBaseURL is the base of an OpenAI-compatible chat API. It and LLMAPIKey are for
	// EngineOpenAI.
	LLMBaseURL string
	LLMAPIKey  Secret

	// ClaudeCredentialName is the variable the claude program reads ClaudeCredential from. They are
	// for EngineClaude.
	ClaudeCredentialName string
	ClaudeCredential     Secret

	// GitHubRepository is the one repository worked on, as owner/name.
	GitHubRepository string
	// GitHubToken is a personal access token. Empty if GitHubAppID, the App ID or client ID of a GitHub App,
	// and GitHubAppKey, its private key as a PEM file, are set.
	GitHubToken  Secret
	GitHubAppID  string
	GitHubAppKey Secret
	// IssueLabel is the label that has work begin for an issue. Empty means that no issue begins any.
	IssueLabel string

	// DatabaseURL is the Postgres database that keeps the work, and DatabaseCACert the PEM certificate
	// of the authority that its server is verified with.
	DatabaseURL    Secret
	DatabaseCACert string
	// Retention is how long work is kept after it has ended.
	Retention time.Duration

	// CommitSignoff is who signs off the commits, as "Name <address>". Empty leaves the line out.
	CommitSignoff string

	// LLMContextTokens is how much the model takes at once. The openai engine leaves old results out of
	// the conversation to stay within it.
	LLMContextTokens int
	// MaxSteps, MaxTokens and MaxDuration bound what the agent does for one issue.
	MaxSteps    int
	MaxTokens   int
	MaxDuration time.Duration
	// DailyWorks bounds how much work begins in a day, in UTC, and DailyTokens what all work uses in it.
	DailyWorks  int
	DailyTokens int
	// MaxConcurrentWorks is how much work runs at once, and MaxConcurrentUnaskedWorks how many of those may
	// be work that nobody asked for.
	MaxConcurrentWorks        int
	MaxConcurrentUnaskedWorks int
	// MaxConcurrentWorksPerPod is how many of them one process runs: several processes share the number.
	MaxConcurrentWorksPerPod int
	// MaxWorkspaces is how many workspaces there may be at once. It is more than MaxConcurrentWorks.
	MaxWorkspaces int
}

var workspacePlans = []string{"small", "medium", "large"}

// The name part cannot start with a dot, which keeps "." and ".." out.
var repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_-][A-Za-z0-9._-]*$`)

var appIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// gitHubTokenPattern matches the tokens that GitHub makes, also those of a GitHub App, which no setting holds,
// whatever stands before them, and the form of the Authorization header git sends: base64 of "x-access-token:" and the token.
var gitHubTokenPattern = regexp.MustCompile(`(?:gh[pousr]_|github_pat_)[A-Za-z0-9_.-]{30,}|eC1hY2Nlc3MtdG9rZW46[A-Za-z0-9+/=]{4,}`)

// 50 characters is GitHub's limit, and it has no commas in names.
var labelPattern = regexp.MustCompile(`^[^,\p{C}\p{Zl}\p{Zp}]{1,50}$`)

// One line of a commit's message, so without characters that end or hide it.
var signoffPattern = regexp.MustCompile(`^[^<>\p{C}\p{Zl}\p{Zp}]{1,100} <[^<>@\s\p{C}]{1,100}@[^<>@\s\p{C}]{1,100}>$`)

// Load reads and validates the settings. The error names every bad variable and no value.
func Load(getenv func(string) string) (Config, error) {
	var errs []error
	required := func(name string) string {
		v := strings.TrimSpace(getenv(name))
		if v == "" {
			errs = append(errs, fmt.Errorf("%s is required", name))
		}
		return v
	}
	optional := func(name, fallback string) string {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			return v
		}
		return fallback
	}

	count := func(name string, fallback, highest int) int {
		n, err := strconv.Atoi(optional(name, strconv.Itoa(fallback)))
		if err != nil || n < 1 || n > highest {
			errs = append(errs, fmt.Errorf("%s must be a number from 1 to %d", name, highest))
		}
		return n
	}

	c := Config{
		Port:             optional("PORT", "8080"),
		APIURL:           required("MINERVA_API_URL"),
		ProjectID:        required("MINERVA_PROJECT_ID"),
		EnvironmentID:    required("MINERVA_ENVIRONMENT_ID"),
		VolumeName:       required("VOLUME_NAME"),
		VolumeDir:        optional("VOLUME_DIR", "/repo"),
		WorkspaceImage:   required("WORKSPACE_IMAGE"),
		WorkspacePlan:    optional("WORKSPACE_PLAN", "small"),
		Engine:           optional("AGENT_ENGINE", EngineOpenAI),
		LLMModel:         required("LLM_MODEL"),
		GitHubRepository: required("GITHUB_REPOSITORY"),
		GitHubToken:      Secret(optional("GITHUB_TOKEN", "")),
		GitHubAppID:      optional("GITHUB_APP_ID", ""),
		GitHubAppKey:     Secret(optional("GITHUB_APP_PRIVATE_KEY", "")),
		IssueLabel:       optional("GITHUB_ISSUE_LABEL", ""),
		DatabaseURL:      Secret(required("DATABASE_URL")),
		DatabaseCACert:   required("DATABASE_CA_CERT"),
		Retention:        time.Duration(count("WORK_RETENTION_DAYS", defaultRetentionDays, maxRetentionDays)) * 24 * time.Hour,
		CommitSignoff:    optional("COMMIT_SIGNOFF", ""),
		MaxSteps:         count("AGENT_MAX_STEPS", defaultMaxSteps, maxSteps),
		MaxDuration:      defaultMaxDuration,
	}
	c.ReviewModel = optional("REVIEW_MODEL", c.LLMModel)
	c.PlanModel = optional("PLAN_MODEL", c.LLMModel)
	tokens := defaultMaxTokens
	switch c.Engine {
	case EngineOpenAI:
		c.LLMBaseURL, c.LLMAPIKey = required("LLM_BASE_URL"), Secret(required("LLM_API_KEY"))
	case EngineClaude:
		tokens = defaultClaudeMaxTokens
		// The program would silently prefer the API key, which is billed separately.
		token, key := optional(claudeToken, ""), optional(claudeAPIKey, "")
		if (token == "") == (key == "") {
			errs = append(errs, fmt.Errorf("exactly one of %s and %s is required", claudeToken, claudeAPIKey))
		}
		c.ClaudeCredentialName, c.ClaudeCredential = claudeToken, Secret(token)
		if key != "" {
			c.ClaudeCredentialName, c.ClaudeCredential = claudeAPIKey, Secret(key)
		}
	default:
		errs = append(errs, fmt.Errorf("AGENT_ENGINE must be %s or %s", EngineOpenAI, EngineClaude))
	}
	c.MaxTokens = count("AGENT_MAX_TOKENS", tokens, maxTokens)
	c.LLMContextTokens = count("LLM_CONTEXT_TOKENS", defaultContextTokens, maxContextTokens)
	// count has complained already about what is not a positive number.
	if c.LLMContextTokens > 0 && c.LLMContextTokens < minContextTokens {
		errs = append(errs, fmt.Errorf("LLM_CONTEXT_TOKENS must be at least %d", minContextTokens))
	}
	c.DailyWorks = count("DAILY_MAX_WORKS", defaultDailyWorks, maxDailyWorks)
	c.DailyTokens = count("DAILY_MAX_TOKENS", defaultDailyTokens, maxDailyTokens)
	if c.DailyTokens < c.MaxTokens {
		errs = append(errs, errors.New("DAILY_MAX_TOKENS must be at least AGENT_MAX_TOKENS, or no work could ever begin"))
	}
	// What limits the number is the platform's quota, the memory and the model's limits.
	c.MaxConcurrentWorks = count("MAX_CONCURRENT_WORKS", 1, math.MaxInt32)
	c.MaxConcurrentUnaskedWorks = count("MAX_CONCURRENT_UNASKED_WORKS", 1, max(c.MaxConcurrentWorks, 1))
	c.MaxConcurrentWorksPerPod = count("MAX_CONCURRENT_WORKS_PER_POD", max(c.MaxConcurrentWorks, 1), max(c.MaxConcurrentWorks, 1))
	// Each work keeps a workspace for its agent while it asks for one for the checks. With no room beyond
	// the agents', they would all wait for each other.
	least := max(c.MaxConcurrentWorks, 1) + 1
	if c.MaxWorkspaces = count("MAX_WORKSPACES", least, math.MaxInt32); c.MaxWorkspaces > 0 && c.MaxWorkspaces < least {
		errs = append(errs, fmt.Errorf("MAX_WORKSPACES must be at least %d, one more than MAX_CONCURRENT_WORKS", least))
	}
	if v := optional("AGENT_MAX_DURATION", ""); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < minDuration || d > maxDuration {
			errs = append(errs, fmt.Errorf("AGENT_MAX_DURATION must be a duration from %s to %s", minDuration, maxDuration))
		}
		c.MaxDuration = d
	}

	if n, err := strconv.Atoi(c.Port); err != nil || n < 1 || n > 65535 {
		errs = append(errs, errors.New("PORT must be a port number"))
	}
	if c.CommitSignoff != "" && !signoffPattern.MatchString(c.CommitSignoff) {
		errs = append(errs, errors.New("COMMIT_SIGNOFF must be a name and an address, as in: Name <name@example.com>"))
	}
	if !slices.Contains(workspacePlans, c.WorkspacePlan) {
		errs = append(errs, fmt.Errorf("WORKSPACE_PLAN must be one of %s", strings.Join(workspacePlans, ", ")))
	}
	if !path.IsAbs(c.VolumeDir) {
		errs = append(errs, errors.New("VOLUME_DIR must be an absolute path"))
	}
	// The key is sent to this URL, so it must be encrypted.
	if c.LLMBaseURL != "" {
		u, err := url.Parse(c.LLMBaseURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			errs = append(errs, errors.New("LLM_BASE_URL must be an https URL without credentials"))
		}
	}
	if c.DatabaseURL != "" {
		u, err := url.Parse(c.DatabaseURL.Reveal())
		if err != nil || u.Scheme != "postgres" && u.Scheme != "postgresql" || u.Host == "" {
			errs = append(errs, errors.New("DATABASE_URL must be a postgres:// URL"))
		}
	}
	if c.GitHubRepository != "" && !repositoryPattern.MatchString(c.GitHubRepository) {
		errs = append(errs, errors.New("GITHUB_REPOSITORY must be owner/name"))
	}

	switch asApp := c.GitHubAppID != "" || c.GitHubAppKey != ""; {
	case asApp && c.GitHubToken != "":
		errs = append(errs, errors.New("GITHUB_TOKEN cannot be set together with GITHUB_APP_ID and GITHUB_APP_PRIVATE_KEY"))
	case !asApp && c.GitHubToken == "":
		errs = append(errs, errors.New("GITHUB_TOKEN, or GITHUB_APP_ID and GITHUB_APP_PRIVATE_KEY, is required"))
	case asApp && c.GitHubAppKey == "":
		errs = append(errs, errors.New("GITHUB_APP_PRIVATE_KEY is required with GITHUB_APP_ID"))
	case asApp && !appIDPattern.MatchString(c.GitHubAppID):
		errs = append(errs, errors.New("GITHUB_APP_ID must be the App ID or the client ID of the GitHub App"))
	}
	if c.IssueLabel != "" && !labelPattern.MatchString(c.IssueLabel) {
		errs = append(errs, errors.New("GITHUB_ISSUE_LABEL must be the name of one label, of at most 50 characters and without a comma"))
	}

	if err := errors.Join(errs...); err != nil {
		return Config{}, fmt.Errorf("configuration: %w", err)
	}
	return c, nil
}

// databasePassword is the part of DatabaseURL that a driver or server could show by itself.
func (c Config) databasePassword() Secret {
	u, err := url.Parse(c.DatabaseURL.Reveal())
	if err != nil || u.User == nil {
		return ""
	}
	password, _ := u.User.Password()
	return Secret(password)
}

// Redact removes the secrets, in the forms they are sent in, from a string that will be shown or
// logged.
func (c Config) Redact(s string) string {
	for _, secret := range []Secret{c.LLMAPIKey, c.ClaudeCredential, c.GitHubToken, c.GitHubAppKey, c.DatabaseURL, c.databasePassword()} {
		if secret != "" {
			s = strings.ReplaceAll(s, secret.Reveal(), secret.String())
		}
	}
	return gitHubTokenPattern.ReplaceAllString(s, Secret("").String())
}
