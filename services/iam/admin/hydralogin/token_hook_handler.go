package hydralogin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/lon9/minerva/db/repo"
)

// errMissingSubject is returned by resolvePrincipal when Hydra's token hook
// request has neither a client_credentials grant (whose principal is
// resolved via Accounts) nor a non-empty subject to fall back to.
var errMissingSubject = errors.New("hydralogin: token hook request missing subject")

var (
	errWorkloadIdentityDisabled = errors.New("hydralogin: workload identity grant but no workload binding store configured")
	errInvalidAssertion         = errors.New("hydralogin: token hook request has no usable JWT bearer assertion")
)

// jwtBearerGrantType is the RFC 7523 grant Workload Identity exchange uses.
const jwtBearerGrantType = "urn:ietf:params:oauth:grant-type:jwt-bearer"

// serviceAccountByHydraClientIDStore is the subset of
// *repo.ServiceAccountRepository TokenHookHandler needs to resolve a Client
// Credentials grant's Hydra client_id back to a ServiceAccount.
type serviceAccountByHydraClientIDStore interface {
	GetByHydraClientID(ctx context.Context, hydraClientID string) (repo.ServiceAccount, error)
}

// platformOperatorStore is the subset of *repo.PlatformOperatorRepository
// TokenHookHandler needs to decide the is_operator claim.
type platformOperatorStore interface {
	IsOperator(ctx context.Context, userID string) (bool, error)
}

// trustedSystemServiceStore is the subset of
// *repo.TrustedSystemServiceRepository TokenHookHandler needs to decide the
// trusted_system_service/service_name claims. GetByServiceAccountID returns
// repo.ErrNotFound for a ServiceAccount that is not registered.
type trustedSystemServiceStore interface {
	GetByServiceAccountID(ctx context.Context, serviceAccountID string) (repo.TrustedSystemService, error)
}

// workloadBindingStore is the subset of *repo.WorkloadIdentityBindingRepository
// TokenHookHandler needs to resolve an RFC 7523 (Workload Identity) grant's
// K8s subject to a ServiceAccount (ADR-0067).
type workloadBindingStore interface {
	GetByIssuerSubject(ctx context.Context, issuer, subject string) (repo.WorkloadIdentityBinding, error)
}

// userStatusStore is the subset of *repo.UserRepository TokenHookHandler needs
// to refuse tokens for a deactivated user (ADR-0139).
type userStatusStore interface {
	GetByID(ctx context.Context, id string) (repo.User, error)
}

// tokenHookRequest mirrors the payload Ory Hydra's OAuth2 Token Hook POSTs
// before issuing a token. Only the fields TokenHookHandler needs are
// modeled; the rest of Hydra's payload is ignored.
//
// Subject is nested under session.id_token, not top-level (confirmed by
// running a real oryd/hydra container through the full
// login->consent->token flow and inspecting its actual request body).
//
// The RFC 7523 JWT Bearer grant has no login flow, yet a real Hydra sends the
// trusted assertion's `sub` in the same place, session.id_token.subject; there
// is no top-level session.subject (confirmed in
// e2e/workload_identity_jwt_bearer_test.go).
type tokenHookRequest struct {
	Session struct {
		IDToken struct {
			Subject string `json:"subject"`
		} `json:"id_token"`
	} `json:"session"`
	Request struct {
		ClientID   string   `json:"client_id"`
		GrantTypes []string `json:"grant_types"`
		// Payload is the token request's form values. For the JWT Bearer
		// grant it carries the presented assertion.
		Payload map[string][]string `json:"payload"`
	} `json:"request"`
}

// Claim names TokenHookHandler adds under the access token's "ext" claim.
// The platform status claims (ADR-0049) are only ever present when true;
// pkg/tokenverify treats an absent claim as false.
const (
	claimPrincipalType        = "principal_type"
	claimPrincipalID          = "principal_id"
	claimIsOperator           = "is_operator"
	claimTrustedSystemService = "trusted_system_service"
	claimServiceName          = "service_name"
	claimServiceGroup         = "service_group"
)

// tokenHookResponse mirrors the response Hydra expects back from the Token
// Hook: claims under session.access_token are merged into the issued access
// token (design doc 3, "TokenHookHandler"). Values are strings, except the
// platform status flags, which are booleans.
type tokenHookResponse struct {
	Session struct {
		AccessToken map[string]any `json:"access_token"`
	} `json:"session"`
}

// TokenHookHandler implements Ory Hydra's OAuth2 Token Hook (design doc 3,
// "JWTに含めるclaim"). Hydra's `sub` claim is not reliably an internal
// Principal id on its own: for the Client Credentials grant it defaults to
// the OAuth2 client_id, not `service_accounts.id`. This handler resolves
// the actual principal and injects `principal_type`/`principal_id` as
// explicit access token claims so the Gateway's JWT verification (6章) never
// has to guess which table a bare `sub` refers to.
//
// It also injects the platform-level status claims (ADR-0049) - `is_operator`
// for a Platform Operator user, `trusted_system_service` and `service_name`
// for a registered trusted system service account - so downstream services
// can decide those without asking IAM per request. Hydra runs this hook for
// every grant, refresh_token included (verified against a real Hydra in
// e2e/refresh_grant_token_hook_test.go), so a grant or revocation takes
// effect at the next token issuance.
//
// The JWT Bearer grant (Workload Identity, ADR-0067) carries the K8s subject
// of the presented projected token as `sub`; it is resolved to the bound
// ServiceAccount via WorkloadBindings. A JWT Bearer request is never treated
// as a user, so it fails closed when WorkloadBindings is nil.
//
// Accounts, Operators and TrustedServices are required; WorkloadBindings is
// only needed where Workload Identity is enabled.
type TokenHookHandler struct {
	Accounts         serviceAccountByHydraClientIDStore
	Operators        platformOperatorStore
	TrustedServices  trustedSystemServiceStore
	WorkloadBindings workloadBindingStore
	// Users, when set, makes the hook refuse a token for a deactivated user on
	// every grant (login, device, refresh_token), so deactivation stops new
	// tokens at once (ADR-0139). A user with no row is not refused.
	Users userStatusStore
	// MCPClients, when set, records when a User's MCP client was last issued a
	// token, which is what the cleanup of unused clients reads (ADR-0165).
	MCPClients mcpClientToucher
}

// mcpClientToucher is the subset of *repo.MCPClientRepository TokenHookHandler needs.
type mcpClientToucher interface {
	Touch(ctx context.Context, clientID string) error
}

func (h *TokenHookHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req tokenHookRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "malformed token hook request", http.StatusBadRequest)
		return
	}

	principalType, principalID, err := h.resolvePrincipal(r.Context(), req)
	if err != nil {
		http.Error(w, "unable to resolve principal", http.StatusForbidden)
		return
	}

	if principalType == "user" {
		if err := h.refuseDeactivated(r.Context(), principalID); err != nil {
			http.Error(w, "user is deactivated or its status cannot be read", http.StatusForbidden)
			return
		}
		h.touchMCPClient(r.Context(), req.Request.ClientID)
	}

	claims, err := h.platformStatusClaims(r.Context(), principalType, principalID)
	if err != nil {
		// Fail closed: never issue a token that silently omits a status claim
		// because the registry could not be read.
		http.Error(w, "unable to resolve platform status", http.StatusForbidden)
		return
	}
	claims[claimPrincipalType] = principalType
	claims[claimPrincipalID] = principalID

	var resp tokenHookResponse
	resp.Session.AccessToken = claims

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

// touchMCPClient records the use of an MCP client. Failing to is logged and does
// not stop the token: the record only decides when an idle client is removed.
func (h *TokenHookHandler) touchMCPClient(ctx context.Context, clientID string) {
	if h.MCPClients == nil {
		return
	}
	if err := h.MCPClients.Touch(ctx, clientID); err != nil {
		slog.ErrorContext(ctx, "iam-admin: record mcp client use", "client_id", clientID, "err", err)
	}
}

// platformStatusClaims returns the ADR-0049 claims for the resolved principal:
// only a user can be a Platform Operator, and only a service account can be a
// trusted system service. Each claim is included only when true.
func (h *TokenHookHandler) platformStatusClaims(ctx context.Context, principalType, principalID string) (map[string]any, error) {
	claims := map[string]any{}

	switch principalType {
	case "user":
		isOperator, err := h.Operators.IsOperator(ctx, principalID)
		if err != nil {
			return nil, fmt.Errorf("hydralogin: check platform operator: %w", err)
		}
		if isOperator {
			claims[claimIsOperator] = true
		}
	case "service_account":
		service, err := h.TrustedServices.GetByServiceAccountID(ctx, principalID)
		if errors.Is(err, repo.ErrNotFound) {
			return claims, nil
		}
		if err != nil {
			return nil, fmt.Errorf("hydralogin: check trusted system service: %w", err)
		}
		claims[claimTrustedSystemService] = true
		if service.ServiceName != nil && *service.ServiceName != "" {
			claims[claimServiceName] = *service.ServiceName
		}
		if service.ServiceGroup != nil && *service.ServiceGroup != "" {
			claims[claimServiceGroup] = *service.ServiceGroup
		}
	}
	return claims, nil
}

// resolvePrincipal implements design doc 3's principal_type/principal_id
// resolution: Client Credentials grants carry the ServiceAccount's Hydra
// client_id as `sub`, so it must be reverse-looked-up via Accounts; every
// other grant type's `sub` is already the internal User id set by
// LoginHandler.AcceptLoginRequest.
func (h *TokenHookHandler) resolvePrincipal(ctx context.Context, req tokenHookRequest) (principalType, principalID string, err error) {
	if hasGrantType(req.Request.GrantTypes, jwtBearerGrantType) {
		return h.resolveWorkloadPrincipal(ctx, req)
	}

	if hasGrantType(req.Request.GrantTypes, "client_credentials") {
		account, err := h.Accounts.GetByHydraClientID(ctx, req.Request.ClientID)
		if err != nil {
			return "", "", err
		}
		return "service_account", account.ID, nil
	}

	if req.Session.IDToken.Subject == "" {
		return "", "", errMissingSubject
	}
	return "user", req.Session.IDToken.Subject, nil
}

// resolveWorkloadPrincipal maps a JWT Bearer grant's (issuer, subject) to its
// bound ServiceAccount. The hook payload has no issuer field, so the issuer is
// read from the presented assertion's iss claim. The claim is not verified here
// because Hydra already did: it only calls the hook once the assertion's
// signature matched a trust grant registered for that exact issuer and subject
// (HydraTrust). The issuer is what tells apart the same subject (for example
// orchestrator's ServiceAccount) in different workload clusters (ADR-0097).
func (h *TokenHookHandler) resolveWorkloadPrincipal(ctx context.Context, req tokenHookRequest) (principalType, principalID string, err error) {
	if h.WorkloadBindings == nil {
		return "", "", errWorkloadIdentityDisabled
	}
	subject := req.Session.IDToken.Subject
	if subject == "" {
		return "", "", errMissingSubject
	}
	issuer, err := assertionIssuer(req.Request.Payload["assertion"])
	if err != nil {
		return "", "", err
	}
	binding, err := h.WorkloadBindings.GetByIssuerSubject(ctx, issuer, subject)
	if err != nil {
		return "", "", fmt.Errorf("hydralogin: get workload identity binding: %w", err)
	}
	return "service_account", binding.ServiceAccountID, nil
}

// assertionIssuer reads the iss claim of the single presented assertion.
func assertionIssuer(assertions []string) (string, error) {
	if len(assertions) != 1 {
		return "", fmt.Errorf("%w: %d assertions", errInvalidAssertion, len(assertions))
	}
	parts := strings.Split(assertions[0], ".")
	if len(parts) != 3 {
		return "", fmt.Errorf("%w: not a JWT", errInvalidAssertion)
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", fmt.Errorf("%w: payload encoding", errInvalidAssertion)
	}
	var claims struct {
		Issuer string `json:"iss"`
	}
	if err := json.Unmarshal(raw, &claims); err != nil || claims.Issuer == "" {
		return "", fmt.Errorf("%w: no iss", errInvalidAssertion)
	}
	return claims.Issuer, nil
}

func hasGrantType(grantTypes []string, want string) bool {
	return slices.Contains(grantTypes, want)
}

var errUserDeactivated = errors.New("hydralogin: user is deactivated")

// refuseDeactivated returns an error when the user is deactivated or its status
// cannot be read (fail closed).
func (h *TokenHookHandler) refuseDeactivated(ctx context.Context, userID string) error {
	if h.Users == nil {
		return nil
	}
	user, err := h.Users.GetByID(ctx, userID)
	if errors.Is(err, repo.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("hydralogin: read user status: %w", err)
	}
	if user.DeactivatedAt != nil {
		return errUserDeactivated
	}
	return nil
}
