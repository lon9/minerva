// Package application wraps the generated ApplicationService, JobService, VolumeService and GitCredentialService and GitHubAppService gRPC stubs
// (docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client: no
// confirmation prompts, no output formatting, just proto-faithful methods
// plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
// (cli/pkg/application) is the only place that layer of judgment belongs.
// It never talks to ApplicationPlatformService (internal-only, no CLI/SDK
// surface).
package application

import (
	"time"

	"google.golang.org/grpc"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// Client is the design doc 8 章 paas.Client.Application field's type.
type Client struct {
	svc            applicationv1.ApplicationServiceClient
	jobs           applicationv1.JobServiceClient
	volumes        applicationv1.VolumeServiceClient
	gitCredentials applicationv1.GitCredentialServiceClient
	githubApp      applicationv1.GitHubAppServiceClient

	createAttempts int
	createBackoff  time.Duration
}

// Default CreateApplication retry policy: the first CreateApplication in an
// Environment returns UNAVAILABLE until the Orchestrator has created the
// Namespace (application-execution-design.md 4 章), which normally takes a
// few seconds.
const (
	defaultCreateAttempts = 5
	defaultCreateBackoff  = time.Second
)

// Option customizes a Client.
type Option func(*Client)

// WithCreateRetry sets how many times CreateApplication is attempted in total
// (attempts >= 1) and the fixed delay between attempts when the server answers
// UNAVAILABLE.
func WithCreateRetry(attempts int, backoff time.Duration) Option {
	return func(c *Client) {
		c.createAttempts = max(attempts, 1)
		c.createBackoff = backoff
	}
}

// NewClient builds an application.Client on top of an already-dialed
// connection (paas.Client.Conn(), which has auth/interceptor plumbing
// already wired - design doc 3-4 章). Callers never construct the generated
// stub client themselves.
func NewClient(cc grpc.ClientConnInterface, opts ...Option) *Client {
	c := &Client{
		svc:            applicationv1.NewApplicationServiceClient(cc),
		jobs:           applicationv1.NewJobServiceClient(cc),
		volumes:        applicationv1.NewVolumeServiceClient(cc),
		gitCredentials: applicationv1.NewGitCredentialServiceClient(cc),
		githubApp:      applicationv1.NewGitHubAppServiceClient(cc),
		createAttempts: defaultCreateAttempts,
		createBackoff:  defaultCreateBackoff,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}
