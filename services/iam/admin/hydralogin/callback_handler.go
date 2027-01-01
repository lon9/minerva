package hydralogin

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/lon9/minerva/pkg/auditlog"
)

// CallbackHandler implements GET /iam/login/callback (design doc 7): it
// completes the Authorization Code flow LoginHandler started with whichever
// identity provider the login-state cookie names (ADR-0120),
// resolves (JIT-provisioning if needed) the internal User it identifies,
// and accepts the originating Hydra login_challenge as that User.
type CallbackHandler struct {
	Hydra     HydraAdmin
	Providers ProviderRegistry
	State     LoginStateCodec
	Users     UserResolver
	// UserStatus, when set, refuses the login of a deactivated user before any
	// grant or Hydra accept (ADR-0139). The token hook refuses it again at issue.
	UserStatus userStatusStore

	// Operators registers the bootstrap Platform Operator (design doc
	// 10.4) on login. Nil disables bootstrap registration entirely (e.g.
	// deployments that provision the first Operator by a different means).
	Operators OperatorRegistrar
	// BootstrapOperatorEmail is the instance's configured initial Platform
	// Operator email (design doc 10.4). Empty disables bootstrap
	// registration even if Operators is set.
	BootstrapOperatorEmail string
	// BootstrapOperatorProvider, when set, restricts the bootstrap match to logins
	// through that provider id. Without it any enabled provider that vouches for
	// the email qualifies, so set it whenever a provider with lax email
	// verification (e.g. an open-signup self-hosted OIDC server) is enabled.
	BootstrapOperatorProvider string

	// ProjectAdmins grants the bootstrap Platform Operator's user_id "strategos"
	// on the internal Project that homes internal system ServiceAccounts
	// (ADR-0025 Decision 1), alongside Operators' platform_operators
	// registration - so the same login also gives them a working
	// IamAdminService/CheckPermission-backed RoleBinding there, not only
	// IamPlatformAdminService's Operator-only surface. Nil disables this
	// grant even if BootstrapOperatorEmail matches; it is wired
	// independently of Operators, so either can be set without the other.
	ProjectAdmins ProjectAdminGranter

	// OrganizationMembers grants the bootstrap Platform Operator's user_id
	// owner membership in the fixed platform Organization (ADR-0058's
	// 2026-09-25 追記 2件目), alongside Operators/ProjectAdmins - wired
	// independently of either, so any subset can be set. A failure here is
	// logged the same way ProjectAdmins' is: it must never block the login
	// itself.
	OrganizationMembers OrganizationMembershipGranter

	// Logger receives the bootstrap-operator-registration failure log below.
	// Nil falls back to slog.Default(). Logged via r.Context() so a record
	// produced during a traced request picks up trace_id/span_id (design
	// doc 11章, pkg/observability.WrapSlogHandler).
	Logger *slog.Logger

	// Audit records logins, JIT provisioning and failed attempts (audit-log-design.md
	// 1.1節). Nil records nothing. Recording never changes the response.
	Audit *LoginAudit
}

func (h *CallbackHandler) logger() *slog.Logger {
	if h.Logger != nil {
		return h.Logger
	}
	return slog.Default()
}

func (h *CallbackHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")
	if code == "" || state == "" {
		http.Error(w, "missing code or state", http.StatusBadRequest)
		return
	}

	// The cookie, not the URL, says which provider and Hydra login_challenge
	// this callback belongs to; a state that does not match it (forged,
	// replayed, another browser's) is refused before any provider is called.
	st, err := h.State.Open(r, state)
	if err != nil {
		h.Audit.failed(r.Context(), unknownProvider, auditlog.OutcomeDenied, AnonymousActorID, reasonInvalidLoginState)
		http.Error(w, "invalid login state", http.StatusBadRequest)
		return
	}
	h.State.ClearCookie(w)
	challenge, providerID := st.LoginChallenge, st.ProviderID

	provider, err := h.Providers.Provider(r.Context(), providerID)
	if err != nil {
		h.Audit.failed(r.Context(), providerID, auditlog.OutcomeDenied, AnonymousActorID, reasonIdentityProviderRejected)
		http.Error(w, "login provider unavailable", http.StatusBadGateway)
		return
	}
	identity, err := provider.Exchange(r.Context(), code, ExchangeParams{Nonce: st.Nonce, CodeVerifier: st.CodeVerifier})
	if err != nil {
		h.Audit.failed(r.Context(), providerID, auditlog.OutcomeDenied, AnonymousActorID, reasonIdentityProviderRejected)
		http.Error(w, "authentication with the identity provider failed", http.StatusBadGateway)
		return
	}

	// Only a provider-verified email is stored: it is displayed in member lists,
	// so an unverified one would let a lax IdP show someone else's address.
	displayEmail := ""
	if identity.EmailVerified {
		displayEmail = identity.Email
	}
	userID, created, err := h.Users.ResolveExternalIdentity(r.Context(), providerID, identity.Subject, displayEmail)
	if err != nil {
		h.Audit.failed(r.Context(), providerID, auditlog.OutcomeError, AnonymousActorID, reasonUserResolutionFailed)
		http.Error(w, "failed to resolve user", http.StatusInternalServerError)
		return
	}
	// The User exists from here on, whether or not the login then completes.
	if created {
		h.Audit.provisioned(r.Context(), providerID, userID)
	}

	if h.UserStatus != nil {
		if err := (&TokenHookHandler{Users: h.UserStatus}).refuseDeactivated(r.Context(), userID); err != nil {
			outcome := auditlog.OutcomeDenied
			reason := reasonUserDeactivated
			status := http.StatusForbidden
			if !errors.Is(err, errUserDeactivated) {
				outcome, reason, status = auditlog.OutcomeError, reasonUserResolutionFailed, http.StatusInternalServerError
			}
			h.Audit.failed(r.Context(), providerID, outcome, userID, reason)
			http.Error(w, "this account is deactivated", status)
			return
		}
	}

	// The bootstrap Operator is matched by email, so the email must be one the
	// provider vouches for (ADR-0120 Risks); account resolution above never
	// used it.
	isBootstrapOperator := h.BootstrapOperatorEmail != "" && identity.EmailVerified &&
		(h.BootstrapOperatorProvider == "" || h.BootstrapOperatorProvider == providerID) &&
		strings.EqualFold(identity.Email, h.BootstrapOperatorEmail)

	// Registration is idempotent (design doc 10.4), so it is safe to call
	// on every login rather than needing to detect "first login"
	// specifically. A failure here must not block the login itself - it is
	// logged rather than surfaced as a request error.
	// The bootstrap email only seeds the first Operator: once another Operator
	// exists, a matching login is an ordinary user and gets none of the
	// bootstrap grants below.
	if h.Operators != nil && isBootstrapOperator {
		registered, err := h.Operators.RegisterBootstrap(r.Context(), userID)
		if err != nil {
			h.logger().ErrorContext(r.Context(), "hydralogin: failed to register bootstrap platform operator", "user_id", userID, "error", err)
		}
		if !registered {
			isBootstrapOperator = false
		}
	}
	if h.ProjectAdmins != nil && isBootstrapOperator {
		if err := h.ProjectAdmins.Grant(r.Context(), userID); err != nil {
			h.logger().ErrorContext(r.Context(), "hydralogin: failed to grant bootstrap platform operator admin on the internal project", "user_id", userID, "error", err)
		}
	}
	if h.OrganizationMembers != nil && isBootstrapOperator {
		if err := h.OrganizationMembers.Grant(r.Context(), userID); err != nil {
			h.logger().ErrorContext(r.Context(), "hydralogin: failed to grant bootstrap platform operator membership in the platform organization", "user_id", userID, "error", err)
		}
	}

	redirectTo, err := h.Hydra.AcceptLoginRequest(r.Context(), challenge, userID)
	if err != nil {
		h.Audit.failed(r.Context(), providerID, auditlog.OutcomeError, userID, reasonLoginAcceptFailed)
		http.Error(w, "failed to accept login request", http.StatusBadGateway)
		return
	}

	h.Audit.loggedIn(r.Context(), providerID, userID)
	http.Redirect(w, r, redirectTo, http.StatusFound)
}
