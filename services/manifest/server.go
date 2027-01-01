package manifest

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/permcheck"
	manifestv1 "github.com/lon9/minerva/proto/paas/manifest/v1"
	"github.com/lon9/minerva/proto/paas/manifest/v1/manifestv1connect"
	engine "github.com/lon9/minerva/sdk/go/manifest"
)

// consoleManager is the label value of what an applied manifest creates. It
// differs from the CLI's default, so a later `apply --prune` never lists it
// (ADR-0179 decision 9).
const consoleManager = "console"

// Server implements manifestv1connect.ManifestServiceHandler.
type Server struct {
	authz    permcheck.Checker
	backends Backends
	limits   Limits
	logger   *slog.Logger
	slots    chan struct{}

	templates     TemplateStore
	organizations Organizations
	audit         auditlog.Recorder

	mu       sync.Mutex
	inFlight map[string]int // by principal id
}

var _ manifestv1connect.ManifestServiceHandler = (*Server)(nil)

// ServerOption configures optional Server collaborators.
type ServerOption func(*Server)

// WithLimits replaces DefaultLimits.
func WithLimits(l Limits) ServerOption { return func(s *Server) { s.limits = l } }

// WithLogger replaces the default logger.
func WithLogger(l *slog.Logger) ServerOption { return func(s *Server) { s.logger = l } }

// WithTemplates gives the Server its template store. Without one the template
// RPCs fail.
func WithTemplates(store TemplateStore) ServerOption {
	return func(s *Server) { s.templates = store }
}

// WithOrganizations lets templates be published to, and read from, an
// Organization. Without it only a Project's own and the common ones are seen.
func WithOrganizations(o Organizations) ServerOption {
	return func(s *Server) { s.organizations = o }
}

// WithAuditRecorder records changes to templates and denials. Without it, or
// with nil, nothing is recorded.
func WithAuditRecorder(r auditlog.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.audit = r
		}
	}
}

// NewServer wires a Server. authz is typically a *pkg/authz.Client (ADR-0012).
func NewServer(authz permcheck.Checker, backends Backends, opts ...ServerOption) *Server {
	s := &Server{authz: authz, backends: backends, limits: DefaultLimits, logger: slog.Default(), audit: auditlog.Discard}
	for _, opt := range opts {
		opt(s)
	}
	s.slots = make(chan struct{}, max(1, s.limits.MaxConcurrent))
	s.inFlight = map[string]int{}
	return s
}

func (s *Server) requirePermission(ctx context.Context, projectID, key string) error {
	return permcheck.Require(ctx, s.logger, s.authz, "manifest", projectID, key, permcheck.WithDeniedAudit(s.audit))
}

// acquire takes one of the slots, refusing rather than queueing. One caller
// cannot take them all.
func (s *Server) acquire(ctx context.Context) (release func(), err error) {
	busy := connect.NewError(connect.CodeResourceExhausted, "manifest: too many manifests are being planned or applied; try again shortly")
	c, err := caller.FromContext(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, "manifest: the caller is unknown")
	}
	id := c.Principal.ID

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inFlight[id] >= max(1, s.limits.MaxConcurrentPerCaller) {
		return nil, busy
	}
	select {
	case s.slots <- struct{}{}:
	default:
		return nil, busy
	}
	s.inFlight[id]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.inFlight[id]--; s.inFlight[id] == 0 {
			delete(s.inFlight, id)
		}
		<-s.slots
	}, nil
}

// request is what PlanManifest and ApplyManifest share.
type request interface {
	GetProjectId() string
	GetEnvironment() string
	GetManifest() string
	GetTemplate() *manifestv1.TemplateSource
}

// run is a parsed and resolved request, ready to plan.
type run struct {
	token   string
	backend Backend
	rs      []engine.Resolved
	// marker is the managed-by label of what this run creates.
	marker string
	// expanded is the manifest a template expanded to, "" otherwise.
	expanded string
}

func (s *Server) prepare(ctx context.Context, req request) (run, error) {
	token := bearerToken(caller.RequestHeaders(ctx).Get("Authorization"))
	if token == "" {
		return run{}, connect.NewError(connect.CodeUnauthenticated, "manifest: an access token is required to act on your behalf")
	}
	manifestYAML, marker, expanded, err := s.source(ctx, req)
	if err != nil {
		return run{}, err
	}
	resources, err := s.parse(manifestYAML)
	if err != nil {
		return run{}, err
	}
	backend, err := s.backends.ForToken(ctx, token)
	if err != nil {
		return run{}, connectError(ctx, err, token)
	}
	rs, err := resolve(ctx, backend.Lookup, resources, req.GetProjectId(), req.GetEnvironment())
	if err != nil {
		backend.Close()
		return run{}, connectError(ctx, err, token)
	}
	return run{token: token, backend: backend, rs: rs, marker: marker, expanded: expanded}, nil
}

func (s *Server) parse(manifestYAML string) ([]engine.Resource, error) {
	invalid := func(format string, args ...any) error {
		return connect.Errorf(connect.CodeInvalidArgument, "manifest: "+format, args...)
	}
	if len(manifestYAML) > s.limits.MaxManifestBytes {
		return nil, invalid("the manifest is larger than %d bytes", s.limits.MaxManifestBytes)
	}
	resources, err := engine.Parse(strings.NewReader(manifestYAML))
	if err != nil {
		return nil, invalid("%s", err)
	}
	if len(resources) == 0 {
		return nil, invalid("the manifest declares no resources")
	}
	if len(resources) > s.limits.MaxResources {
		return nil, invalid("the manifest declares more than %d resources", s.limits.MaxResources)
	}
	return resources, nil
}

// resolve pins every resource to the request's Project. A manifest may name it,
// as an exported one does, but no other (ADR-0179).
func resolve(ctx context.Context, lookup engine.Lookup, resources []engine.Resource, projectID, environment string) ([]engine.Resolved, error) {
	projects, err := lookup.Projects(ctx)
	if err != nil {
		return nil, err
	}
	name := ""
	for _, p := range projects {
		if p.GetProjectId() == projectID {
			name = p.GetName()
		}
	}
	pinned := make([]engine.Resource, len(resources))
	for i, r := range resources {
		if ref := r.Metadata.Project; ref != "" && ref != projectID && ref != name {
			return nil, connect.Errorf(connect.CodeInvalidArgument, "manifest: document %d names the Project %q; a manifest can only be applied to the Project it was sent to", r.Document, ref)
		}
		// One spelling, so references within the manifest match each other.
		r.Metadata.Project = ""
		pinned[i] = r
	}
	pinned, err = engine.ApplyEnvironment(pinned, environment)
	if err != nil {
		return nil, connect.Errorf(connect.CodeInvalidArgument, "manifest: %s", err)
	}
	ordered, err := engine.Order(pinned)
	if err != nil {
		return nil, err
	}
	rs, err := engine.Resolve(ctx, lookup, ordered, engine.Scope{Project: projectID, Environment: environment})
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		if r.ProjectID != projectID {
			return nil, connect.NewError(connect.CodeInvalidArgument, "manifest: the Project of the request was not found")
		}
	}
	return rs, nil
}

func (s *Server) disabledServices(ctx context.Context, r run, projectID string) ([]string, error) {
	needed := engine.ServicesFor(r.rs)
	if len(needed) == 0 {
		return nil, nil
	}
	disabled, err := r.backend.Services.DisabledServices(ctx, projectID, needed)
	if err != nil {
		return nil, connectError(ctx, err, r.token)
	}
	return disabled, nil
}

// PlanManifest reports what ApplyManifest would do. It writes nothing.
func (s *Server) PlanManifest(ctx context.Context, req *manifestv1.PlanManifestRequest) (*manifestv1.PlanManifestResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionApply); err != nil {
		return nil, err
	}
	release, err := s.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, s.limits.PlanTimeout)
	defer cancel()
	r, err := s.prepare(ctx, req)
	if err != nil {
		return nil, err
	}
	defer r.backend.Close()

	disabled, err := s.disabledServices(ctx, r, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	finder := engine.AbsentWhenDisabled(r.backend.Finder)
	plan, err := engine.BuildPlan(ctx, finder, r.rs, engine.Marking{Manager: r.marker})
	if err != nil {
		return nil, connectError(ctx, err, r.token)
	}
	hash, err := engine.PlanHash(plan)
	if err != nil {
		s.logger.ErrorContext(ctx, "manifest: hash plan", "error", err)
		return nil, connect.NewError(connect.CodeInternal, "manifest: the plan could not be identified")
	}
	missing, err := engine.MissingSecretVersions(ctx, finder, plan)
	if err != nil {
		return nil, connectError(ctx, err, r.token)
	}
	return &manifestv1.PlanManifestResponse{
		PlanHash: hash, Entries: planEntries(plan), DisabledServices: disabled,
		MissingSecrets: missingSecrets(plan, missing), HasChanges: plan.HasChanges(), ExpandedManifest: r.expanded,
	}, nil
}

// bearerToken returns the token of an Authorization header, "" when there is
// none.
func bearerToken(h string) string {
	const prefix = "Bearer "
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(h[len(prefix):])
}

// remaining is how long the token is still valid for, false when it does not
// say. The edge has verified the token before this service sees it.
func remaining(token string, now time.Time) (time.Duration, bool) {
	exp, ok := expiry(token)
	if !ok {
		return 0, false
	}
	return exp.Sub(now), true
}
