package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/services/application/githubcred"
)

const (
	headerGitHubEvent    = "X-GitHub-Event"
	headerGitHubDelivery = "X-GitHub-Delivery"
	maxDeliveryIDBytes   = 64
)

// GitHubCredentialFinder finds the github-app credentials for one repository of
// an installation, across the workload clusters.
type GitHubCredentialFinder interface {
	ByRepository(ctx context.Context, installationID, repositoryID int64) ([]githubcred.Credential, error)
}

// AutoBuildApplications lists the Applications of a credential's Environment
// whose autoBuild uses the credential.
type AutoBuildApplications interface {
	ApplicationsUsingCredential(ctx context.Context, clusterID, namespace, credentialName string) ([]paasv1beta1.Application, error)
}

// GitHubInstallations reads and corrects the mirrored state of an installation.
type GitHubInstallations interface {
	GetInstallation(ctx context.Context, installationID int64) (*paasv1beta1.GitHubInstallation, error)
	SetInstallationState(ctx context.Context, installationID int64, state paasv1beta1.GitHubInstallationState) error
}

// GitHubAppConfig turns on POST /webhooks/github-app (ADR-0121 Decision 5).
type GitHubAppConfig struct {
	// Secret is the App's webhook secret, shared by every installation.
	Secret        []byte
	Credentials   GitHubCredentialFinder
	Applications  AutoBuildApplications
	Installations GitHubInstallations
}

type deliveryKey struct{}

// DeliveryID returns the X-GitHub-Delivery id of the request ctx belongs to, or "".
func DeliveryID(ctx context.Context) string {
	id, _ := ctx.Value(deliveryKey{}).(string)
	return id
}

// githubAppEvent is the subset of a GitHub App webhook the receiver reads.
type githubAppEvent struct {
	Action       string `json:"action"`
	Installation struct {
		ID int64 `json:"id"`
	} `json:"installation"`
	Repository struct {
		ID       int64  `json:"id"`
		FullName string `json:"full_name"`
	} `json:"repository"`
}

// receiveGitHubApp runs: size limit → verify the App's signature → dispatch on
// the event. The signature is checked before the body is parsed, and a failure
// answers an identical 401.
func (h *Handler) receiveGitHubApp(w http.ResponseWriter, r *http.Request) {
	app := h.cfg.GitHubApp
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, h.cfg.MaxBodyBytes))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !verifyAppSignature(r.Header.Get(headerGitHubSignature), body, app.Secret) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ctx := r.Context()
	if id := r.Header.Get(headerGitHubDelivery); id != "" && len(id) <= maxDeliveryIDBytes {
		ctx = context.WithValue(ctx, deliveryKey{}, id)
	}
	var ev githubAppEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	switch r.Header.Get(headerGitHubEvent) {
	case "push":
		h.githubAppPush(ctx, w, r, body, ev)
	case "installation":
		h.githubAppInstallation(ctx, w, ev)
	default:
		// ping, installation_repositories and anything else: acknowledged. A repository
		// removed from an installation is caught when a token is minted, since GitHub
		// refuses it then; nothing is mirrored for it.
		w.WriteHeader(http.StatusOK)
	}
}

func verifyAppSignature(signature string, body, secret []byte) bool {
	if len(secret) == 0 {
		return false
	}
	return verifyGitHub(signature, body, secret) == nil
}

// githubAppInstallation mirrors suspend, unsuspend and deleted into the
// installation's state. It is a correction for display and early rejection, never
// the basis of access: every token is minted against GitHub.
func (h *Handler) githubAppInstallation(ctx context.Context, w http.ResponseWriter, ev githubAppEvent) {
	var state paasv1beta1.GitHubInstallationState
	switch ev.Action {
	case "suspend":
		state = paasv1beta1.GitHubInstallationSuspended
	case "unsuspend":
		state = paasv1beta1.GitHubInstallationActive
	case "deleted":
		state = paasv1beta1.GitHubInstallationDeleted
	default:
		w.WriteHeader(http.StatusOK)
		return
	}
	if ev.Installation.ID <= 0 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	err := h.cfg.GitHubApp.Installations.SetInstallationState(ctx, ev.Installation.ID, state)
	if err != nil {
		h.cfg.Logger.ErrorContext(ctx, "webhook: set github installation state", "installation_id", ev.Installation.ID, "delivery_id", DeliveryID(ctx), "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// githubAppPush creates a Build for every Application that auto-builds the
// pushed branch with a credential for the pushed repository.
func (h *Handler) githubAppPush(ctx context.Context, w http.ResponseWriter, r *http.Request, body []byte, ev githubAppEvent) {
	p, err := parsePush(ProviderGitHub, r.Header, body)
	if err != nil || ev.Installation.ID <= 0 || ev.Repository.ID <= 0 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if p.Ignored {
		w.WriteHeader(http.StatusOK)
		return
	}
	status, err := h.buildPushTargets(ctx, ev, p)
	if err != nil {
		h.cfg.Logger.ErrorContext(ctx, "webhook: github app push", "installation_id", ev.Installation.ID, "repository_id", ev.Repository.ID, "delivery_id", DeliveryID(ctx), "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(status)
}

// buildPushTargets returns 202 when at least one Build was created, 200 when none
// was due, and the most retryable failure otherwise (429, then 503, then 500) so
// GitHub redelivers.
func (h *Handler) buildPushTargets(ctx context.Context, ev githubAppEvent, p push) (int, error) {
	app := h.cfg.GitHubApp
	creds, err := app.Credentials.ByRepository(ctx, ev.Installation.ID, ev.Repository.ID)
	if err != nil {
		return 0, fmt.Errorf("find credentials: %w", err)
	}
	created, worst := 0, 0
	for _, cred := range creds {
		targets, err := h.pushTargets(ctx, cred, ev, p)
		if err != nil {
			return 0, err
		}
		cctx := ctx
		if cred.ClusterID != "" {
			cctx = kubeclient.WithCluster(ctx, cred.ClusterID)
		}
		for i := range targets {
			target := &targets[i]
			projectID := target.Labels[paasv1beta1.LabelProjectID]
			environmentID := target.Labels[paasv1beta1.LabelEnvironmentID]
			built, err := h.alreadyBuilt(cctx, projectID, environmentID, target.Name, p.Commit)
			if err != nil {
				return 0, fmt.Errorf("scan builds of %s: %w", target.Name, err)
			}
			if built {
				continue
			}
			if err := h.createBuild(cctx, target, p.Commit); err != nil {
				worst = moreRetryable(worst, h.triggerErrorStatus(cctx, target.Name, err))
				continue
			}
			created++
		}
	}
	switch {
	case isRetryable(worst):
		// Redelivery is safe: a commit that already has a Build is skipped.
		return worst, nil
	case created > 0:
		return http.StatusAccepted, nil
	case worst != 0:
		return worst, nil
	}
	return http.StatusOK, nil
}

// pushTargets are the Applications of one credential to build for this push.
// The credential's Project must still own an Active installation (a second check
// behind the one made when the credential was created), and the Application's URL
// must be the credential's repository: the token cannot read any other.
func (h *Handler) pushTargets(ctx context.Context, cred githubcred.Credential, ev githubAppEvent, p push) ([]paasv1beta1.Application, error) {
	app := h.cfg.GitHubApp
	gc := cred.Credential
	installation, err := app.Installations.GetInstallation(ctx, ev.Installation.ID)
	if err != nil {
		if errors.Is(err, ErrInstallationNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("get installation: %w", err)
	}
	if installation.Spec.ProjectID != gc.Labels[paasv1beta1.LabelProjectID] || installation.Status.State != paasv1beta1.GitHubInstallationActive {
		return nil, nil
	}
	candidates, err := app.Applications.ApplicationsUsingCredential(ctx, cred.ClusterID, gc.Namespace, gc.Name)
	if err != nil {
		return nil, fmt.Errorf("list applications: %w", err)
	}
	var out []paasv1beta1.Application
	for i := range candidates {
		auto := candidates[i].Spec.AutoBuild
		if auto == nil || !auto.Enabled || auto.Branch != p.Branch || !urlIsRepository(auto.URL, gc.Spec.GitHub) {
			continue
		}
		out = append(out, candidates[i])
	}
	return out, nil
}

// urlIsRepository reports whether rawURL is https://github.com/<full name>[.git].
func urlIsRepository(rawURL string, repo *paasv1beta1.GitCredentialGitHub) bool {
	if repo == nil {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Hostname(), paasv1beta1.GitHubHost) {
		return false
	}
	path := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
	return strings.EqualFold(path, repo.RepositoryFullName)
}

// isRetryable reports whether GitHub should redeliver after this status.
func isRetryable(status int) bool {
	return status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable || status == http.StatusInternalServerError
}

// moreRetryable keeps the status GitHub should react to most: a 429 (back off)
// before a 503, before a 500, before a rejection that retrying will not fix.
func moreRetryable(current, candidate int) int {
	rank := func(status int) int {
		switch status {
		case http.StatusTooManyRequests:
			return 4
		case http.StatusServiceUnavailable:
			return 3
		case http.StatusInternalServerError:
			return 2
		case 0:
			return 0
		}
		return 1
	}
	if rank(candidate) > rank(current) {
		return candidate
	}
	return current
}

// ErrInstallationNotFound is returned by GitHubInstallations when no such link exists.
var ErrInstallationNotFound = errors.New("webhook: github installation not found")

// KubeGitHubInstallations reads and updates GitHubInstallation objects in the
// platform Namespace.
type KubeGitHubInstallations struct {
	client    client.Client
	namespace string
}

var _ GitHubInstallations = (*KubeGitHubInstallations)(nil)

// NewKubeGitHubInstallations wires the store over the Platform cluster's client.
func NewKubeGitHubInstallations(c client.Client, namespace string) *KubeGitHubInstallations {
	return &KubeGitHubInstallations{client: c, namespace: namespace}
}

func (k *KubeGitHubInstallations) GetInstallation(ctx context.Context, installationID int64) (*paasv1beta1.GitHubInstallation, error) {
	var gi paasv1beta1.GitHubInstallation
	key := client.ObjectKey{Namespace: k.namespace, Name: paasv1beta1.GitHubInstallationName(installationID)}
	if err := k.client.Get(ctx, key, &gi); err != nil {
		if client.IgnoreNotFound(err) == nil {
			return nil, ErrInstallationNotFound
		}
		return nil, err
	}
	return &gi, nil
}

// SetInstallationState records the state; an installation nobody linked is not an error.
func (k *KubeGitHubInstallations) SetInstallationState(ctx context.Context, installationID int64, state paasv1beta1.GitHubInstallationState) error {
	gi, err := k.GetInstallation(ctx, installationID)
	if errors.Is(err, ErrInstallationNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if gi.Status.State == state {
		return nil
	}
	gi.Status.State = state
	return k.client.Update(ctx, gi)
}

// ClusterCredentialApplications lists the Applications that use a credential, on the
// credential's cluster.
type ClusterCredentialApplications struct{ clusters githubcred.ClusterSource }

var _ AutoBuildApplications = (*ClusterCredentialApplications)(nil)

// NewClusterCredentialApplications wires the lister over the workload clusters.
func NewClusterCredentialApplications(c githubcred.ClusterSource) *ClusterCredentialApplications {
	return &ClusterCredentialApplications{clusters: c}
}

func (c *ClusterCredentialApplications) ApplicationsUsingCredential(ctx context.Context, clusterID, namespace, credentialName string) ([]paasv1beta1.Application, error) {
	cl, err := c.clusters.Client(clusterID)
	if err != nil {
		return nil, err
	}
	var list paasv1beta1.ApplicationList
	if err := cl.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	var out []paasv1beta1.Application
	for i := range list.Items {
		if a := list.Items[i].Spec.AutoBuild; a != nil && a.CredentialRef == credentialName {
			out = append(out, list.Items[i])
		}
	}
	return out, nil
}
