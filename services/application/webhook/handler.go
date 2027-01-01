package webhook

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/services/build"
)

// DefaultMaxBodyBytes is the request body limit (ADR-0084: 1 MiB).
const DefaultMaxBodyBytes = 1 << 20

// dedupPageSize is the page size used when scanning an Application's Builds
// for one already made from the pushed commit.
const dedupPageSize = 100

var (
	// ErrApplicationNotFound is returned by Applications when no such Application exists.
	ErrApplicationNotFound = errors.New("webhook: application not found")
	// ErrSecretNotFound is returned by Secrets when the Application has no webhook secret.
	ErrSecretNotFound = errors.New("webhook: webhook secret not found")
)

// Applications finds an Application in the workload cluster a webhook URL
// names (ADR-0097). The URL names it so that this unauthenticated endpoint
// never has to ask every cluster (CF-22).
type Applications interface {
	FindApplication(ctx context.Context, clusterID, applicationID string) (*paasv1beta1.Application, error)
}

// Secrets returns the Application's webhook secret.
type Secrets interface {
	WebhookSecret(ctx context.Context, applicationID string) ([]byte, error)
}

// Builds is the part of build.Service the receiver uses.
type Builds interface {
	TriggerBuild(ctx context.Context, in build.TriggerInput) (*paasv1beta1.Build, error)
	ListBuilds(ctx context.Context, projectID, environmentID, applicationID string, pageSize int, pageToken string) ([]paasv1beta1.Build, string, error)
}

// Config holds the Handler's collaborators.
type Config struct {
	Applications Applications
	Secrets      Secrets
	Builds       Builds
	// MaxBodyBytes defaults to DefaultMaxBodyBytes.
	MaxBodyBytes int64
	// GitHubApp, if set, also serves POST /webhooks/github-app (ADR-0121).
	GitHubApp *GitHubAppConfig
	// OnBuildTriggered, if set, is called after each Build is created (audit).
	OnBuildTriggered func(ctx context.Context, app *paasv1beta1.Application, b *paasv1beta1.Build, commit string)
	Logger           *slog.Logger
}

// Handler serves POST /webhooks/git/{cluster_id}/{application_id} and, when configured, POST /webhooks/github-app.
type Handler struct {
	cfg Config
	mux *http.ServeMux
}

// NewHandler builds the receiver.
func NewHandler(cfg Config) *Handler {
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	h := &Handler{cfg: cfg, mux: http.NewServeMux()}
	h.mux.HandleFunc("POST /webhooks/git/{cluster_id}/{application_id}", h.receive)
	if cfg.GitHubApp != nil {
		h.mux.HandleFunc("POST /webhooks/github-app", h.receiveGitHubApp)
	}
	return h
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

// receive runs: size limit → authenticate → parse → branch match → dedup →
// CreateBuild. Every authentication failure answers an identical 401 so the
// endpoint does not reveal which Application IDs exist.
func (h *Handler) receive(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, h.cfg.MaxBodyBytes))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	ctx, app, provider, ok := h.authenticate(ctx, r, body)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	p, err := parsePush(provider, r.Header, body)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	auto := app.Spec.AutoBuild
	if p.Ignored || auto == nil || !auto.Enabled || p.Branch != auto.Branch {
		w.WriteHeader(http.StatusOK)
		return
	}

	projectID := app.Labels[paasv1beta1.LabelProjectID]
	environmentID := app.Labels[paasv1beta1.LabelEnvironmentID]
	built, err := h.alreadyBuilt(ctx, projectID, environmentID, app.Name, p.Commit)
	if err != nil {
		h.cfg.Logger.ErrorContext(ctx, "webhook: scan builds", "application_id", app.Name, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if built {
		w.WriteHeader(http.StatusOK)
		return
	}

	h.trigger(ctx, w, app, p.Commit)
}

// authenticate verifies the request and returns the context to use from here
// on, routed to the Application's workload cluster.
func (h *Handler) authenticate(ctx context.Context, r *http.Request, body []byte) (context.Context, *paasv1beta1.Application, Provider, bool) {
	id := r.PathValue("application_id")
	if !workloadid.Valid(workloadid.Application, id) {
		return ctx, nil, "", false
	}
	clusterID := r.PathValue("cluster_id")
	app, err := h.cfg.Applications.FindApplication(ctx, clusterID, id)
	if err != nil {
		if !errors.Is(err, ErrApplicationNotFound) {
			h.cfg.Logger.ErrorContext(ctx, "webhook: find application", "application_id", id, "cluster_id", clusterID, "error", err)
		}
		return ctx, nil, "", false
	}
	ctx = kubeclient.WithCluster(ctx, clusterID)
	secret, err := h.cfg.Secrets.WebhookSecret(ctx, id)
	if err != nil {
		if !errors.Is(err, ErrSecretNotFound) {
			h.cfg.Logger.ErrorContext(ctx, "webhook: read secret", "application_id", id, "error", err)
		}
		return ctx, nil, "", false
	}
	provider, err := verify(r.Header, body, secret)
	if err != nil {
		return ctx, nil, "", false
	}
	return ctx, app, provider, true
}

// alreadyBuilt reports whether a push of commit needs no Build: one from it is
// Pending, Running or Succeeded, or it failed and a later push has been built
// since. A Failed one alone does not count, so a retried push can rebuild; but a
// signed delivery can be sent again at any time, and must not put an old commit
// over a newer one. Two concurrent deliveries can both pass this check; the cost
// is one redundant Build, bounded by the environment's queue limit.
func (h *Handler) alreadyBuilt(ctx context.Context, projectID, environmentID, applicationID, commit string) (bool, error) {
	var failedAt, otherPushAt time.Time
	token := ""
	for {
		page, next, err := h.cfg.Builds.ListBuilds(ctx, projectID, environmentID, applicationID, dedupPageSize, token)
		if err != nil {
			return false, err
		}
		for i := range page {
			g := page[i].Spec.Source.Git
			if g == nil {
				continue
			}
			created := page[i].CreationTimestamp.Time
			switch {
			case g.Ref != commit:
				if page[i].Annotations[paasv1beta1.AnnotationBuildTrigger] == paasv1beta1.BuildTriggerWebhook && created.After(otherPushAt) {
					otherPushAt = created
				}
			case !buildEndedWithoutImage(page[i].Status.Phase):
				return true, nil
			case created.After(failedAt):
				failedAt = created
			}
		}
		if next == "" {
			// failedAt stays zero for a commit never built.
			return !failedAt.IsZero() && otherPushAt.After(failedAt), nil
		}
		token = next
	}
}

func (h *Handler) trigger(ctx context.Context, w http.ResponseWriter, app *paasv1beta1.Application, commit string) {
	if err := h.createBuild(ctx, app, commit); err != nil {
		h.writeTriggerError(ctx, w, app.Name, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// createBuild creates the Build for a push to the Application's branch and
// reports it to OnBuildTriggered.
func (h *Handler) createBuild(ctx context.Context, app *paasv1beta1.Application, commit string) error {
	auto := app.Spec.AutoBuild
	builder := auto.Builder
	if builder == "" {
		builder = paasv1beta1.BuilderBuildpacks
	}
	b, err := h.cfg.Builds.TriggerBuild(ctx, build.TriggerInput{
		ProjectID:     app.Labels[paasv1beta1.LabelProjectID],
		EnvironmentID: app.Labels[paasv1beta1.LabelEnvironmentID],
		ApplicationID: app.Name,
		Source: paasv1beta1.BuildSource{
			Type: paasv1beta1.BuildSourceGit,
			Git:  &paasv1beta1.GitSource{URL: auto.URL, Ref: commit, CredentialRef: auto.CredentialRef, ContextDir: auto.ContextDir, DockerfilePath: auto.DockerfilePath},
		},
		Builder: builder,
		Trigger: paasv1beta1.BuildTriggerWebhook,
	})
	if err != nil {
		return err
	}
	if h.cfg.OnBuildTriggered != nil {
		h.cfg.OnBuildTriggered(ctx, app, b, commit)
	}
	return nil
}

// writeTriggerError maps a CreateBuild failure to a status the sender acts on:
// 429 and 503 invite a redelivery; the rest do not.
func (h *Handler) writeTriggerError(ctx context.Context, w http.ResponseWriter, applicationID string, err error) {
	status := h.triggerErrorStatus(ctx, applicationID, err)
	http.Error(w, http.StatusText(status), status)
}

// triggerErrorStatus is the HTTP status for a CreateBuild failure, logging the
// unexpected ones.
func (h *Handler) triggerErrorStatus(ctx context.Context, applicationID string, err error) int {
	var notReady *build.NamespaceNotReadyError
	switch {
	case errors.Is(err, build.ErrBuildQueueFull):
		return http.StatusTooManyRequests
	case errors.As(err, &notReady):
		return http.StatusServiceUnavailable
	case errors.Is(err, build.ErrInvalidArgument):
		h.cfg.Logger.WarnContext(ctx, "webhook: build rejected", "application_id", applicationID, "error", err)
		return http.StatusUnprocessableEntity
	default:
		h.cfg.Logger.ErrorContext(ctx, "webhook: create build", "application_id", applicationID, "error", err)
		return http.StatusInternalServerError
	}
}

// buildEndedWithoutImage reports a Build that is over and produced nothing, so a
// repeated delivery of the same commit may start a new one.
func buildEndedWithoutImage(p paasv1beta1.BuildPhase) bool {
	return p == paasv1beta1.BuildPhaseFailed || p == paasv1beta1.BuildPhaseCancelled
}
