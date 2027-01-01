// Package hydralogin implements IAM Admin's Hydra login & consent provider
// HTTP surface (design doc 7): the small set of endpoints Hydra redirects
// browsers to during the OAuth2/OIDC Authorization Code flow, which Hydra
// itself cannot serve because it holds no user store.
package hydralogin

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
)

// HydraAdmin is the subset of Ory Hydra's Admin API the login provider
// needs (design doc 7).
type HydraAdmin interface {
	// GetLoginRequest validates that challenge is a live login_challenge
	// Hydra issued, and reports whether Hydra already has a live login
	// session for the browser (skip=true, e.g. a page reload re-triggering
	// the SPA's Authorization Code flow while Hydra's own session cookie is
	// still valid) along with the subject (User id) that session belongs
	// to. It returns an error if the challenge is missing, expired, or
	// already used.
	GetLoginRequest(ctx context.Context, challenge string) (skip bool, subject string, err error)

	// AcceptLoginRequest tells Hydra that challenge's principal has been
	// authenticated as subject (the resolved User id), and returns the URL
	// to redirect the browser to next (design doc 7: "accept login
	// requestをsubject=user_idで呼び、返却されたredirect_toへリダイレクト").
	AcceptLoginRequest(ctx context.Context, challenge, subject string) (redirectTo string, err error)

	// GetConsentRequest validates that challenge is a live consent_challenge
	// Hydra issued, and returns what was requested and by which client.
	GetConsentRequest(ctx context.Context, challenge string) (ConsentRequest, error)

	// AcceptConsentRequest tells Hydra which scope and audience are granted,
	// and returns the URL to redirect the browser to next. An audience not
	// granted here never appears in the token's `aud`.
	AcceptConsentRequest(ctx context.Context, challenge string, grantedScope, grantedAudience []string) (redirectTo string, err error)

	// RejectConsentRequest tells Hydra the user refused, and returns the URL to
	// redirect the browser to next.
	RejectConsentRequest(ctx context.Context, challenge string) (redirectTo string, err error)

	// GetLogoutRequest validates that challenge is a live logout_challenge
	// Hydra issued (design doc 5.1: RP-Initiated Logout at
	// /oauth2/sessions/logout redirects here). It returns an error if the
	// challenge is missing, expired, or already used.
	GetLogoutRequest(ctx context.Context, challenge string) error

	// AcceptLogoutRequest tells Hydra to end the session challenge refers
	// to, and returns the URL to redirect the browser to next. Phase1 has
	// no logout confirmation screen (same rationale as
	// AcceptConsentRequest), so LogoutHandler always accepts outright.
	AcceptLogoutRequest(ctx context.Context, challenge string) (redirectTo string, err error)
}

// ConsentRequest is what a consent_challenge asks for.
type ConsentRequest struct {
	RequestedScope    []string
	RequestedAudience []string
	ClientID          string
	// Subject is the signed-in User's id.
	Subject string
	// RedirectURIs is where the browser returns to: the one this authorization
	// request names, or the registered ones when it names none.
	RedirectURIs []string
	ClientName   string
	// ClientAudience are the audiences the client is registered for.
	ClientAudience []string
	// DeviceFlow is true for a device authorization grant (RFC 8628).
	DeviceFlow bool
}

// UserResolver resolves a verified external identity to an internal User
// id, JIT-provisioning a new User on first login via that identity (design
// doc 3). Implemented in production by
// (*repo.UserRepository).ResolveExternalIdentity. created is true only when this
// call provisioned the User, which the audit log records (audit-log-design.md 1.1節).
type UserResolver interface {
	ResolveExternalIdentity(ctx context.Context, provider, providerSubject, email string) (userID string, created bool, err error)
}

// OperatorRegistrar grants the bootstrap login the Platform Operator role
// (design doc 10.2-10.4), independent of the Tenant RBAC engine. It registers
// userID only while no other Operator exists and reports whether userID is an
// Operator afterwards, so a repeat login is idempotent but a second identity
// matching the bootstrap email is refused. Implemented in production by
// (*repo.PlatformOperatorRepository).RegisterBootstrap.
type OperatorRegistrar interface {
	RegisterBootstrap(ctx context.Context, userID string) (registered bool, err error)
}

// ProjectAdminGranter idempotently grants userID "strategos" on the internal
// Project that homes internal system ServiceAccounts (ADR-0025 Decision 1).
// Implemented in production by (*admin.InternalProjectAdminService).Grant.
type ProjectAdminGranter interface {
	Grant(ctx context.Context, userID string) error
}

// OrganizationMembershipGranter idempotently makes userID an owner member of
// the fixed platform Organization (services/organization.PlatformOrganizationID,
// ADR-0058's 2026-09-25 追記 2件目). Implemented in production by
// (*admin.PlatformOrganizationMembershipService).Grant, which calls
// Organization Service's OrganizationPlatformAdminService over gRPC (the
// membership data lives in Organization Service's own database, unlike
// ProjectAdminGranter's RoleBinding which IAM Admin can write directly).
type OrganizationMembershipGranter interface {
	Grant(ctx context.Context, userID string) error
}

// LoginHandler implements GET /iam/login (design doc 7, ADR-0120): it
// validates the login_challenge against Hydra, then redirects to the chosen
// identity provider. It does not itself decide who the user is - that is
// resolved once the provider redirects back to the callback handler.
//
// The provider comes from the `provider` query parameter. Without it, a lone
// enabled provider is used directly and several are offered on a chooser page.
type LoginHandler struct {
	Hydra     HydraAdmin
	Providers ProviderRegistry
	State     LoginStateCodec
}

func (h *LoginHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	challenge := r.URL.Query().Get("login_challenge")
	if challenge == "" {
		http.Error(w, "missing login_challenge", http.StatusBadRequest)
		return
	}

	skip, subject, err := h.Hydra.GetLoginRequest(r.Context(), challenge)
	if err != nil {
		http.Error(w, "invalid login_challenge", http.StatusBadRequest)
		return
	}

	if skip {
		// Hydra already has a live login session for this browser (its own
		// session cookie is still valid, e.g. a page reload re-triggering
		// the SPA's Authorization Code flow) - accept immediately instead
		// of bouncing through the IdP again.
		redirectTo, err := h.Hydra.AcceptLoginRequest(r.Context(), challenge, subject)
		if err != nil {
			http.Error(w, "failed to accept login request", http.StatusBadGateway)
			return
		}
		http.Redirect(w, r, redirectTo, http.StatusFound)
		return
	}

	providerID := r.URL.Query().Get("provider")
	if providerID == "" {
		infos, err := h.Providers.Enabled(r.Context())
		if err != nil {
			http.Error(w, "login providers unavailable", http.StatusBadGateway)
			return
		}
		switch len(infos) {
		case 0:
			http.Error(w, "no login provider is enabled", http.StatusServiceUnavailable)
			return
		case 1:
			providerID = infos[0].ID
		default:
			renderProviderChooser(w, challenge, infos)
			return
		}
	}

	provider, err := h.Providers.Provider(r.Context(), providerID)
	if errors.Is(err, ErrProviderNotFound) {
		http.Error(w, "unknown login provider", http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, "login providers unavailable", http.StatusBadGateway)
		return
	}

	st, pkceChallenge, err := h.State.NewLoginState(challenge, providerID)
	if err != nil {
		http.Error(w, "failed to start login", http.StatusInternalServerError)
		return
	}
	authURL, err := provider.AuthCodeURL(r.Context(), AuthRequest{State: st.State, Nonce: st.Nonce, CodeChallenge: pkceChallenge})
	if err != nil {
		http.Error(w, "login provider unavailable", http.StatusBadGateway)
		return
	}
	// The state cookie ties the callback to this browser and carries the
	// login_challenge, provider id, nonce and PKCE verifier (login_state.go).
	if err := h.State.SetCookie(w, st); err != nil {
		http.Error(w, "failed to start login", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, authURL, http.StatusFound)
}

var providerChooserTemplate = template.Must(template.New("chooser").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Sign in</title>
<style>body{font-family:system-ui,sans-serif;max-width:22rem;margin:4rem auto;padding:0 1rem}
a.p{display:block;margin:.6rem 0;padding:.7rem 1rem;border:1px solid #888;border-radius:.4rem;text-decoration:none;color:inherit;text-align:center}
a.p:hover{background:rgba(128,128,128,.15)}</style></head>
<body><h1>Sign in</h1>
{{range .}}<a class="p" href="{{.Href}}">{{.Name}}</a>
{{end}}</body></html>`))

func renderProviderChooser(w http.ResponseWriter, challenge string, infos []ProviderInfo) {
	type entry struct {
		Href template.URL
		Name string
	}
	entries := make([]entry, 0, len(infos))
	for _, info := range infos {
		q := url.Values{"login_challenge": {challenge}, "provider": {info.ID}}
		entries = append(entries, entry{Href: template.URL("/iam/login?" + q.Encode()), Name: info.DisplayName})
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	_ = providerChooserTemplate.Execute(w, entries)
}

// ProvidersHandler implements GET /iam/login/providers: the enabled login
// providers as JSON, for login screens that render their own buttons. It
// exposes only id, type and display name - never anything secret.
type ProvidersHandler struct {
	Providers ProviderRegistry
}

func (h *ProvidersHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	infos, err := h.Providers.Enabled(r.Context())
	if err != nil {
		http.Error(w, "login providers unavailable", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"providers": infos})
}
