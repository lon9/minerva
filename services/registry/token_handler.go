package registry

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/tokenverify"
)

// auditActionTokenIssue is the audit action (audit-log-design.md 4.1節:
// service.resource.verb) for one scope of an issued docker token. docker
// push/pull themselves are not audited individually in v1 (design 4章).
const auditActionTokenIssue = "registry.tokens.issue"

const auditResourceRepository = "repository"

// MaxScopesPerRequest bounds the scopes of one token request: each costs up to
// two CheckPermission calls and an audit event.
const MaxScopesPerRequest = 16

// MaxBasicCredentialLength bounds the username and the password of Basic
// credentials. A Minerva access token (a JWT) is the longest legitimate
// password; anything larger is refused before it reaches Hydra or the verifier.
const MaxBasicCredentialLength = 8192

// retryAfterSeconds is the Retry-After hint of a 503.
const retryAfterSeconds = "5"

// Authenticating resolves Basic credentials to a verified identity
// (*Authenticator).
type Authenticating interface {
	Authenticate(ctx context.Context, username, password string) (tokenverify.Identity, error)
}

// TokenHandlerConfig wires the Docker Registry v2 token endpoint.
type TokenHandlerConfig struct {
	// Service is the `service` query value zot sends; requests for any other
	// service are refused.
	Service string
	// Realm is shown in the Basic challenge.
	Realm         string
	Authenticator Authenticating
	Authorizer    *Authorizer
	Issuer        *TokenIssuer
	// ProjectAgents turns on the kubelet pull path (ADR-0132): Basic credentials
	// with the username ProjectAgentUsername carry a Pod's ServiceAccount token,
	// which IAM verifies and maps to a Project agent. nil means the username is
	// an ordinary ServiceAccount client_id.
	ProjectAgents ProjectAgentResolver
	// Audit records every issued scope; nil means auditlog.Discard.
	Audit  auditlog.Recorder
	Logger *slog.Logger
	// OnDeniedSuppressed is called once per denied audit event dropped as a
	// repeat within DefaultDeniedDedupeWindow (ADR-0094); nil ignores it.
	OnDeniedSuppressed func()
	// DeniedDedupeNow is the clock of the denied dedupe; nil means time.Now.
	DeniedDedupeNow func() time.Time
}

// NewTokenHandler returns the `GET /token` handler of the Docker token
// authentication flow. Every request must carry Basic credentials: there is no
// anonymous access (design 2章).
func NewTokenHandler(cfg TokenHandlerConfig) http.Handler {
	if cfg.Audit == nil {
		cfg.Audit = auditlog.Discard
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.OnDeniedSuppressed == nil {
		cfg.OnDeniedSuppressed = func() {}
	}
	return &tokenHandler{
		cfg:    cfg,
		denied: newDeniedDeduper(DefaultDeniedDedupeWindow, DefaultDeniedDedupeCapacity, cfg.DeniedDedupeNow),
	}
}

type tokenHandler struct {
	cfg    TokenHandlerConfig
	denied *deniedDeduper
}

func (h *tokenHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	query := r.URL.Query()
	if query.Get("service") != h.cfg.Service {
		http.Error(w, "unknown service", http.StatusBadRequest)
		return
	}
	requester, ok := h.identifyRequester(w, r)
	if !ok {
		return
	}
	scopes := query["scope"]
	if len(scopes) > MaxScopesPerRequest {
		http.Error(w, "too many scopes", http.StatusBadRequest)
		return
	}
	h.logMalformedScopes(r, requester, scopes)
	decisions, err := requester.authorize(r.Context(), h.cfg.Authorizer, scopes)
	if err != nil {
		w.Header().Set("Retry-After", retryAfterSeconds)
		http.Error(w, "authorization backend unavailable", http.StatusServiceUnavailable)
		return
	}
	access := make([]Access, len(decisions))
	for i, d := range decisions {
		access[i] = d.Access
	}
	signed, err := h.cfg.Issuer.Issue(requester.subject, access)
	if err != nil {
		h.cfg.Logger.ErrorContext(r.Context(), "registry: issue token", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h.recordIssued(r.Context(), requester, decisions)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"token":        signed.Token,
		"access_token": signed.Token,
		"expires_in":   signed.ExpiresIn,
		"issued_at":    signed.IssuedAt.UTC().Format("2006-01-02T15:04:05Z"),
	})
}

// requester is who a token request was made by, after authentication: either an
// IAM identity (Basic credentials) or a Project agent derived from a Pod token.
type requester struct {
	subject  string
	actor    auditlog.ActorType
	clientID string
	// origin is extra audit metadata (the Pod's cluster, Namespace and
	// ServiceAccount for a Project agent).
	origin    map[string]string
	authorize func(ctx context.Context, a *Authorizer, scopes []string) ([]Decision, error)
}

func (h *tokenHandler) identifyRequester(w http.ResponseWriter, r *http.Request) (requester, bool) {
	if user, pass, ok := r.BasicAuth(); ok && user == ProjectAgentUsername && h.cfg.ProjectAgents != nil {
		return h.identifyProjectAgent(w, r, pass)
	}
	identity, ok := h.authenticate(w, r)
	if !ok {
		return requester{}, false
	}
	return requester{
		subject: identity.Principal.ID, actor: actorType(identity), clientID: identity.ClientID,
		authorize: func(ctx context.Context, a *Authorizer, scopes []string) ([]Decision, error) {
			return a.Authorize(ctx, identity.Principal, scopes)
		},
	}, true
}

func (h *tokenHandler) identifyProjectAgent(w http.ResponseWriter, r *http.Request, podToken string) (requester, bool) {
	if podToken == "" || len(podToken) > MaxBasicCredentialLength {
		h.refuseCredentials(w, r, ProjectAgentUsername)
		return requester{}, false
	}
	agent, err := h.cfg.ProjectAgents.ResolveProjectAgent(r.Context(), podToken)
	switch {
	case err == nil:
	case errors.Is(err, ErrProjectAgentRejected):
		h.refuseCredentials(w, r, ProjectAgentUsername)
		return requester{}, false
	default:
		h.cfg.Logger.ErrorContext(r.Context(), "registry: resolve project agent", "error", err)
		http.Error(w, "authentication backend unavailable", http.StatusServiceUnavailable)
		return requester{}, false
	}
	return requester{
		subject: agent.Principal, actor: auditlog.ActorServiceAccount,
		origin: map[string]string{"cluster_id": agent.ClusterID, "namespace": agent.Namespace, "service_account": agent.ServiceAccount},
		authorize: func(ctx context.Context, a *Authorizer, scopes []string) ([]Decision, error) {
			return a.AuthorizePull(ctx, agent.ProjectID, scopes)
		},
	}, true
}

func (h *tokenHandler) refuseCredentials(w http.ResponseWriter, r *http.Request, user string) {
	// Never log the password; a token-like username is truncated to bound log size.
	h.cfg.Logger.WarnContext(r.Context(), "registry: credentials refused",
		"client_id", truncateForLog(user), "remote_addr", r.RemoteAddr)
	w.Header().Set("WWW-Authenticate", `Basic realm="`+h.cfg.Realm+`"`)
	http.Error(w, "unauthorized", http.StatusUnauthorized)
}

// logMalformedScopes leaves a trace of scopes the authorizer drops silently
// (path traversal, uppercase, bad actions): they have no project to audit, so
// the log is the only place a probing client shows up. The text is
// attacker-chosen, so each scope is truncated.
func (h *tokenHandler) logMalformedScopes(r *http.Request, c requester, scopes []string) {
	var malformed []string
	for _, raw := range scopes {
		if _, err := ParseScope(raw); err != nil {
			malformed = append(malformed, truncateForLog(raw))
		}
	}
	if len(malformed) == 0 {
		return
	}
	h.cfg.Logger.WarnContext(r.Context(), "registry: malformed scope dropped",
		"principal_id", c.subject, "client_id", truncateForLog(c.clientID),
		"remote_addr", r.RemoteAddr, "scopes", malformed)
}

func (h *tokenHandler) authenticate(w http.ResponseWriter, r *http.Request) (tokenverify.Identity, bool) {
	user, pass, hasBasic := r.BasicAuth()
	var identity tokenverify.Identity
	err := ErrInvalidCredentials
	if hasBasic && len(user) <= MaxBasicCredentialLength && len(pass) <= MaxBasicCredentialLength {
		identity, err = h.cfg.Authenticator.Authenticate(r.Context(), user, pass)
	}
	switch {
	case err == nil:
		return identity, true
	case errors.Is(err, ErrInvalidCredentials):
		h.refuseCredentials(w, r, user)
	default:
		// An outage must not read as bad credentials; the detail stays in the log.
		h.cfg.Logger.ErrorContext(r.Context(), "registry: authenticate", "error", err)
		http.Error(w, "authentication backend unavailable", http.StatusServiceUnavailable)
	}
	return tokenverify.Identity{}, false
}

// recordIssued writes one event per well-formed scope. A malformed scope has no
// project to attribute and was answered with empty actions already.
func (h *tokenHandler) recordIssued(ctx context.Context, c requester, decisions []Decision) {
	for _, d := range decisions {
		outcome := auditlog.OutcomeSuccess
		if len(d.Access.Actions) == 0 {
			outcome = auditlog.OutcomeDenied
			if !h.denied.Allow(deniedKey(c.subject, d)) {
				h.cfg.OnDeniedSuppressed()
				continue
			}
		}
		h.cfg.Audit.Record(ctx, auditlog.Event{
			ProjectID:    d.Scope.ProjectID,
			ActorType:    c.actor,
			ActorID:      c.subject,
			Action:       auditActionTokenIssue,
			ResourceType: auditResourceRepository,
			ResourceID:   d.Scope.Repository,
			Outcome:      outcome,
			Metadata:     auditlog.MetadataWithClientID(tokenEventMetadata(d.Scope.Actions, d.Access.Actions, c.origin), c.clientID),
		})
	}
}

// deniedKey identifies one repeatable denial: who asked for which actions on
// which repository. The \x00 separator cannot occur in any component.
func deniedKey(subject string, d Decision) string {
	return strings.Join([]string{
		subject, d.Scope.ProjectID, d.Scope.Repository, strings.Join(d.Scope.Actions, ","),
	}, "\x00")
}

func actorType(identity tokenverify.Identity) auditlog.ActorType {
	switch {
	case identity.IsOperator:
		return auditlog.ActorOperator
	case identity.Principal.Type == rbac.PrincipalServiceAccount:
		return auditlog.ActorServiceAccount
	default:
		return auditlog.ActorUser
	}
}

func tokenEventMetadata(requested, granted []string, origin map[string]string) string {
	b, err := json.Marshal(struct {
		Requested []string          `json:"requested_actions"`
		Granted   []string          `json:"granted_actions"`
		Origin    map[string]string `json:"origin,omitempty"`
	}{Requested: requested, Granted: granted, Origin: origin})
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

const maxLoggedClientIDLength = 128

func truncateForLog(s string) string {
	if len(s) > maxLoggedClientIDLength {
		return s[:maxLoggedClientIDLength]
	}
	return s
}
