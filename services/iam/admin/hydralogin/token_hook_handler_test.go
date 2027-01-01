package hydralogin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

type fakeHydraTokenHookAccounts struct {
	gotHydraClientID string
	account          repo.ServiceAccount
	err              error
}

func (f *fakeHydraTokenHookAccounts) GetByHydraClientID(ctx context.Context, hydraClientID string) (repo.ServiceAccount, error) {
	f.gotHydraClientID = hydraClientID
	if f.err != nil {
		return repo.ServiceAccount{}, f.err
	}
	return f.account, nil
}

type fakeTokenHookOperators struct {
	isOperator bool
	err        error
	gotUserIDs []string
}

func (f *fakeTokenHookOperators) IsOperator(ctx context.Context, userID string) (bool, error) {
	f.gotUserIDs = append(f.gotUserIDs, userID)
	return f.isOperator, f.err
}

// fakeTokenHookTrustedServices returns service when registered, and
// repo.ErrNotFound otherwise - the real repository's contract for a
// ServiceAccount absent from trusted_system_services.
type fakeTokenHookTrustedServices struct {
	registered bool
	service    repo.TrustedSystemService
	err        error
	gotIDs     []string
}

func (f *fakeTokenHookTrustedServices) GetByServiceAccountID(ctx context.Context, serviceAccountID string) (repo.TrustedSystemService, error) {
	f.gotIDs = append(f.gotIDs, serviceAccountID)
	if f.err != nil {
		return repo.TrustedSystemService{}, f.err
	}
	if !f.registered {
		return repo.TrustedSystemService{}, repo.ErrNotFound
	}
	return f.service, nil
}

// newTokenHookHandler builds a handler whose principal is neither a Platform
// Operator nor a trusted system service.
func newTokenHookHandler(accounts *fakeHydraTokenHookAccounts) *hydralogin.TokenHookHandler {
	return &hydralogin.TokenHookHandler{
		Accounts:        accounts,
		Operators:       &fakeTokenHookOperators{},
		TrustedServices: &fakeTokenHookTrustedServices{},
	}
}

func serveTokenHook(t *testing.T, h *hydralogin.TokenHookHandler, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/iam/token-hook", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeAccessTokenClaims(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var resp struct {
		Session struct {
			AccessToken map[string]any `json:"access_token"`
		} `json:"session"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return resp.Session.AccessToken
}

func tokenHookRequestBody(t *testing.T, subject, clientID string, grantTypes []string) []byte {
	t.Helper()
	body := map[string]any{
		"request": map[string]any{
			"client_id":   clientID,
			"grant_types": grantTypes,
		},
		// Matches real Hydra's actual payload shape (confirmed by running
		// a real oryd/hydra container through the full login flow):
		// subject is nested under session.id_token, not top-level.
		"session": map[string]any{
			"id_token": map[string]any{
				"subject": subject,
			},
		},
	}
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal request body: %v", err)
	}
	return b
}

func TestTokenHookHandler_ServeHTTP_userAuthorizationCodeGrantInjectsUserPrincipal(t *testing.T) {
	// Arrange
	accounts := &fakeHydraTokenHookAccounts{}
	h := newTokenHookHandler(accounts)
	body := tokenHookRequestBody(t, "user-uuid-1", "web-client", []string{"authorization_code"})
	req := httptest.NewRequest(http.MethodPost, "/iam/token-hook", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var resp struct {
		Session struct {
			AccessToken map[string]string `json:"access_token"`
		} `json:"session"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Session.AccessToken["principal_type"] != "user" {
		t.Fatalf("principal_type = %q, want %q", resp.Session.AccessToken["principal_type"], "user")
	}
	if resp.Session.AccessToken["principal_id"] != "user-uuid-1" {
		t.Fatalf("principal_id = %q, want %q", resp.Session.AccessToken["principal_id"], "user-uuid-1")
	}
	if accounts.gotHydraClientID != "" {
		t.Fatalf("Accounts.GetByHydraClientID called with %q, want no call for a user grant", accounts.gotHydraClientID)
	}
}

func TestTokenHookHandler_ServeHTTP_refreshTokenGrantInjectsUserPrincipal(t *testing.T) {
	// Arrange
	accounts := &fakeHydraTokenHookAccounts{}
	h := newTokenHookHandler(accounts)
	body := tokenHookRequestBody(t, "user-uuid-1", "web-client", []string{"refresh_token"})
	req := httptest.NewRequest(http.MethodPost, "/iam/token-hook", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
}

func TestTokenHookHandler_ServeHTTP_clientCredentialsGrantInjectsServiceAccountPrincipal(t *testing.T) {
	// Arrange
	accounts := &fakeHydraTokenHookAccounts{
		account: repo.ServiceAccount{ID: "sa-uuid-1"},
	}
	h := newTokenHookHandler(accounts)
	body := tokenHookRequestBody(t, "hydra-client-1", "hydra-client-1", []string{"client_credentials"})
	req := httptest.NewRequest(http.MethodPost, "/iam/token-hook", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var resp struct {
		Session struct {
			AccessToken map[string]string `json:"access_token"`
		} `json:"session"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Session.AccessToken["principal_type"] != "service_account" {
		t.Fatalf("principal_type = %q, want %q", resp.Session.AccessToken["principal_type"], "service_account")
	}
	if resp.Session.AccessToken["principal_id"] != "sa-uuid-1" {
		t.Fatalf("principal_id = %q, want %q", resp.Session.AccessToken["principal_id"], "sa-uuid-1")
	}
	if accounts.gotHydraClientID != "hydra-client-1" {
		t.Fatalf("Accounts.GetByHydraClientID called with %q, want %q", accounts.gotHydraClientID, "hydra-client-1")
	}
}

func TestTokenHookHandler_ServeHTTP_unknownServiceAccountClientIDReturns403(t *testing.T) {
	// Arrange
	accounts := &fakeHydraTokenHookAccounts{err: errors.New("not found")}
	h := newTokenHookHandler(accounts)
	body := tokenHookRequestBody(t, "hydra-client-unknown", "hydra-client-unknown", []string{"client_credentials"})
	req := httptest.NewRequest(http.MethodPost, "/iam/token-hook", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestTokenHookHandler_ServeHTTP_malformedBodyReturns400(t *testing.T) {
	// Arrange
	accounts := &fakeHydraTokenHookAccounts{}
	h := newTokenHookHandler(accounts)
	req := httptest.NewRequest(http.MethodPost, "/iam/token-hook", bytes.NewReader([]byte("not-json")))
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestTokenHookHandler_ServeHTTP_missingSubjectOnNonClientCredentialsGrantReturns403(t *testing.T) {
	// Arrange
	accounts := &fakeHydraTokenHookAccounts{}
	h := newTokenHookHandler(accounts)
	body := tokenHookRequestBody(t, "", "web-client", []string{"authorization_code"})
	req := httptest.NewRequest(http.MethodPost, "/iam/token-hook", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestTokenHookHandler_ServeHTTP_registeredPlatformOperatorUserGetsIsOperatorClaim(t *testing.T) {
	// Arrange
	operators := &fakeTokenHookOperators{isOperator: true}
	h := &hydralogin.TokenHookHandler{
		Accounts:        &fakeHydraTokenHookAccounts{},
		Operators:       operators,
		TrustedServices: &fakeTokenHookTrustedServices{},
	}
	body := tokenHookRequestBody(t, "operator-uuid-1", "web-client", []string{"authorization_code"})

	// Act
	claims := decodeAccessTokenClaims(t, serveTokenHook(t, h, body))

	// Assert
	if claims["is_operator"] != true {
		t.Errorf("is_operator = %v, want true", claims["is_operator"])
	}
	if claims["principal_id"] != "operator-uuid-1" {
		t.Errorf("principal_id = %v, want %q (existing claims must be unchanged)", claims["principal_id"], "operator-uuid-1")
	}
	if len(operators.gotUserIDs) != 1 || operators.gotUserIDs[0] != "operator-uuid-1" {
		t.Errorf("Operators.IsOperator called with %v, want [operator-uuid-1]", operators.gotUserIDs)
	}
}

func TestTokenHookHandler_ServeHTTP_userWhoIsNotAnOperatorGetsNoPlatformStatusClaims(t *testing.T) {
	// Arrange
	h := newTokenHookHandler(&fakeHydraTokenHookAccounts{})
	body := tokenHookRequestBody(t, "user-uuid-1", "web-client", []string{"authorization_code"})

	// Act
	claims := decodeAccessTokenClaims(t, serveTokenHook(t, h, body))

	// Assert: absent, not false - a missing claim is how "not privileged" is expressed
	for _, key := range []string{"is_operator", "trusted_system_service", "service_name"} {
		if _, present := claims[key]; present {
			t.Errorf("claim %q present (%v), want it omitted", key, claims[key])
		}
	}
}

func TestTokenHookHandler_ServeHTTP_operatorLookupIsAlsoDoneOnRefreshTokenGrant(t *testing.T) {
	// Arrange: ADR-0049 - a revoked Operator must lose the claim at the next refresh
	operators := &fakeTokenHookOperators{isOperator: true}
	h := &hydralogin.TokenHookHandler{
		Accounts:        &fakeHydraTokenHookAccounts{},
		Operators:       operators,
		TrustedServices: &fakeTokenHookTrustedServices{},
	}
	body := tokenHookRequestBody(t, "operator-uuid-1", "web-client", []string{"refresh_token"})

	// Act
	claims := decodeAccessTokenClaims(t, serveTokenHook(t, h, body))

	// Assert
	if claims["is_operator"] != true {
		t.Errorf("is_operator = %v, want true", claims["is_operator"])
	}
	if len(operators.gotUserIDs) != 1 {
		t.Errorf("Operators.IsOperator calls = %d, want 1", len(operators.gotUserIDs))
	}
}

func TestTokenHookHandler_ServeHTTP_trustedServiceAccountGetsTrustedClaimsWithRegistryServiceName(t *testing.T) {
	// Arrange
	serviceName := "project"
	trusted := &fakeTokenHookTrustedServices{
		registered: true,
		service:    repo.TrustedSystemService{ServiceAccountID: "sa-uuid-1", ServiceName: &serviceName},
	}
	operators := &fakeTokenHookOperators{}
	h := &hydralogin.TokenHookHandler{
		Accounts:        &fakeHydraTokenHookAccounts{account: repo.ServiceAccount{ID: "sa-uuid-1"}},
		Operators:       operators,
		TrustedServices: trusted,
	}
	body := tokenHookRequestBody(t, "hydra-client-1", "hydra-client-1", []string{"client_credentials"})

	// Act
	claims := decodeAccessTokenClaims(t, serveTokenHook(t, h, body))

	// Assert
	if claims["trusted_system_service"] != true {
		t.Errorf("trusted_system_service = %v, want true", claims["trusted_system_service"])
	}
	if claims["service_name"] != "project" {
		t.Errorf("service_name = %v, want %q", claims["service_name"], "project")
	}
	if claims["principal_type"] != "service_account" || claims["principal_id"] != "sa-uuid-1" {
		t.Errorf("principal = %v/%v, want service_account/sa-uuid-1", claims["principal_type"], claims["principal_id"])
	}
	if _, present := claims["is_operator"]; present {
		t.Errorf("is_operator present for a service account, want omitted")
	}
	if len(operators.gotUserIDs) != 0 {
		t.Errorf("Operators.IsOperator called for a service account: %v", operators.gotUserIDs)
	}
	if len(trusted.gotIDs) != 1 || trusted.gotIDs[0] != "sa-uuid-1" {
		t.Errorf("TrustedServices lookup ids = %v, want [sa-uuid-1] (the resolved ServiceAccount id, not the Hydra client_id)", trusted.gotIDs)
	}
}

func TestTokenHookHandler_ServeHTTP_trustedServiceAccountWithoutServiceNameGetsNoServiceNameClaim(t *testing.T) {
	// Arrange
	h := &hydralogin.TokenHookHandler{
		Accounts:        &fakeHydraTokenHookAccounts{account: repo.ServiceAccount{ID: "sa-uuid-1"}},
		Operators:       &fakeTokenHookOperators{},
		TrustedServices: &fakeTokenHookTrustedServices{registered: true, service: repo.TrustedSystemService{ServiceAccountID: "sa-uuid-1"}},
	}
	body := tokenHookRequestBody(t, "hydra-client-1", "hydra-client-1", []string{"client_credentials"})

	// Act
	claims := decodeAccessTokenClaims(t, serveTokenHook(t, h, body))

	// Assert
	if claims["trusted_system_service"] != true {
		t.Errorf("trusted_system_service = %v, want true", claims["trusted_system_service"])
	}
	if _, present := claims["service_name"]; present {
		t.Errorf("service_name present (%v), want omitted when the registry row has none", claims["service_name"])
	}
}

func TestTokenHookHandler_ServeHTTP_tenantServiceAccountNotInRegistryGetsNoTrustedClaims(t *testing.T) {
	// Arrange: a tenant may create an SA with the same *name* as a trusted service,
	// but only registry membership (by id) confers the claims.
	h := &hydralogin.TokenHookHandler{
		Accounts:        &fakeHydraTokenHookAccounts{account: repo.ServiceAccount{ID: "tenant-sa-uuid", Name: "project"}},
		Operators:       &fakeTokenHookOperators{},
		TrustedServices: &fakeTokenHookTrustedServices{registered: false},
	}
	body := tokenHookRequestBody(t, "hydra-client-2", "hydra-client-2", []string{"client_credentials"})

	// Act
	claims := decodeAccessTokenClaims(t, serveTokenHook(t, h, body))

	// Assert
	for _, key := range []string{"trusted_system_service", "service_name", "is_operator"} {
		if _, present := claims[key]; present {
			t.Errorf("claim %q present (%v), want it omitted", key, claims[key])
		}
	}
	if claims["principal_id"] != "tenant-sa-uuid" {
		t.Errorf("principal_id = %v, want %q", claims["principal_id"], "tenant-sa-uuid")
	}
}

func TestTokenHookHandler_ServeHTTP_operatorLookupFailureFailsTokenIssuance(t *testing.T) {
	// Arrange
	h := &hydralogin.TokenHookHandler{
		Accounts:        &fakeHydraTokenHookAccounts{},
		Operators:       &fakeTokenHookOperators{err: errors.New("db down")},
		TrustedServices: &fakeTokenHookTrustedServices{},
	}
	body := tokenHookRequestBody(t, "user-uuid-1", "web-client", []string{"authorization_code"})

	// Act
	rec := serveTokenHook(t, h, body)

	// Assert: fail-closed - never issue a token that silently omits the claim
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestTokenHookHandler_ServeHTTP_trustedRegistryLookupFailureFailsTokenIssuance(t *testing.T) {
	// Arrange
	h := &hydralogin.TokenHookHandler{
		Accounts:        &fakeHydraTokenHookAccounts{account: repo.ServiceAccount{ID: "sa-uuid-1"}},
		Operators:       &fakeTokenHookOperators{},
		TrustedServices: &fakeTokenHookTrustedServices{err: errors.New("db down")},
	}
	body := tokenHookRequestBody(t, "hydra-client-1", "hydra-client-1", []string{"client_credentials"})

	// Act
	rec := serveTokenHook(t, h, body)

	// Assert
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestTokenHookHandler_ServeHTTP_trustedServiceAccountGetsServiceGroupClaimWithoutServiceName(t *testing.T) {
	// Arrange: a per-cluster account (ADR-0098) has a group but no name.
	group := "database"
	h := &hydralogin.TokenHookHandler{
		Accounts:  &fakeHydraTokenHookAccounts{account: repo.ServiceAccount{ID: "sa-uuid-1"}},
		Operators: &fakeTokenHookOperators{},
		TrustedServices: &fakeTokenHookTrustedServices{registered: true,
			service: repo.TrustedSystemService{ServiceAccountID: "sa-uuid-1", ServiceGroup: &group}},
	}
	body := tokenHookRequestBody(t, "hydra-client-1", "hydra-client-1", []string{"client_credentials"})

	// Act
	claims := decodeAccessTokenClaims(t, serveTokenHook(t, h, body))

	// Assert
	if claims["service_group"] != "database" {
		t.Errorf("service_group = %v, want database", claims["service_group"])
	}
	if _, present := claims["service_name"]; present {
		t.Errorf("service_name present (%v), want omitted", claims["service_name"])
	}
}

type fakeMCPToucher struct {
	touched []string
	err     error
}

func (f *fakeMCPToucher) Touch(_ context.Context, clientID string) error {
	f.touched = append(f.touched, clientID)
	return f.err
}

func TestTokenHookHandler_recordsUseOfAUsersClient(t *testing.T) {
	cases := map[string]error{"recorded": nil, "a failed record does not block the token": errors.New("db down")}
	for name, touchErr := range cases {
		t.Run(name, func(t *testing.T) {
			toucher := &fakeMCPToucher{err: touchErr}
			h := newTokenHookHandler(&fakeHydraTokenHookAccounts{})
			h.MCPClients = toucher

			rec := serveTokenHook(t, h, tokenHookRequestBody(t, "user-uuid-1", "mcp-client-1", []string{"refresh_token"}))

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body)
			}
			if !reflect.DeepEqual(toucher.touched, []string{"mcp-client-1"}) {
				t.Errorf("touched = %v", toucher.touched)
			}
		})
	}
}
