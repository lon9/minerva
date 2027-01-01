package hydralogin_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

type fakeUserResolver struct {
	userID  string
	created bool
	err     error

	gotProvider        string
	gotProviderSubject string
	gotEmail           string
}

func (f *fakeUserResolver) ResolveExternalIdentity(ctx context.Context, provider, providerSubject, email string) (string, bool, error) {
	f.gotProvider = provider
	f.gotProviderSubject = providerSubject
	f.gotEmail = email
	return f.userID, f.created, f.err
}

type fakeOperatorRegistrar struct {
	err error
	// operatorsAlreadyExist makes RegisterBootstrap refuse, as the repository
	// does when another user is already a Platform Operator.
	operatorsAlreadyExist bool

	gotUserID string
	callCount int
}

func (f *fakeOperatorRegistrar) RegisterBootstrap(ctx context.Context, userID string) (bool, error) {
	f.gotUserID = userID
	f.callCount++
	return !f.operatorsAlreadyExist && f.err == nil, f.err
}

type fakeProjectAdminGranter struct {
	err error

	gotUserID string
	callCount int
}

func (f *fakeProjectAdminGranter) Grant(ctx context.Context, userID string) error {
	f.gotUserID = userID
	f.callCount++
	return f.err
}

type fakeOrganizationMembershipGranter struct {
	err error

	gotUserID string
	callCount int
}

func (f *fakeOrganizationMembershipGranter) Grant(ctx context.Context, userID string) error {
	f.gotUserID = userID
	f.callCount++
	return f.err
}

func TestCallbackHandler_ServeHTTP_missingCodeReturns400(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{}
	google := &fakeProvider{}
	users := &fakeUserResolver{}
	h := &hydralogin.CallbackHandler{Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users}
	req := httptest.NewRequest(http.MethodGet, "/iam/login/callback?state=login-challenge-123", nil)
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if google.gotCode != "" {
		t.Fatalf("Google.Exchange called with code %q, want no call", google.gotCode)
	}
}

func TestCallbackHandler_ServeHTTP_missingStateReturns400(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{}
	google := &fakeProvider{}
	users := &fakeUserResolver{}
	h := &hydralogin.CallbackHandler{Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users}
	req := httptest.NewRequest(http.MethodGet, "/iam/login/callback?code=auth-code-abc", nil)
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if google.gotCode != "" {
		t.Fatalf("Google.Exchange called with code %q, want no call", google.gotCode)
	}
}

func TestCallbackHandler_ServeHTTP_googleExchangeFailureReturns502(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{}
	google := &fakeProvider{exchangeErr: errors.New("google unreachable")}
	users := &fakeUserResolver{}
	h := &hydralogin.CallbackHandler{Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
	if google.gotCode != "auth-code-abc" {
		t.Fatalf("Google.Exchange code = %q, want %q", google.gotCode, "auth-code-abc")
	}
	if users.gotProvider != "" {
		t.Fatalf("Users.FindOrCreateByExternalIdentity called with provider %q, want no call", users.gotProvider)
	}
}

func TestCallbackHandler_ServeHTTP_userResolutionFailureReturns500(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "alice@example.com"}}
	users := &fakeUserResolver{err: errors.New("db unavailable")}
	h := &hydralogin.CallbackHandler{Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	if users.gotProviderSubject != "google-sub-1" {
		t.Fatalf("Users.FindOrCreateByExternalIdentity providerSubject = %q, want %q", users.gotProviderSubject, "google-sub-1")
	}
	if hydra.gotAcceptSubject != "" {
		t.Fatalf("Hydra.AcceptLoginRequest called with subject %q, want no call", hydra.gotAcceptSubject)
	}
}

func TestCallbackHandler_ServeHTTP_hydraAcceptFailureReturns502(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{acceptErr: errors.New("hydra unreachable")}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "alice@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	h := &hydralogin.CallbackHandler{Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
	if hydra.gotAcceptSubject != "user-1" {
		t.Fatalf("Hydra.AcceptLoginRequest subject = %q, want %q", hydra.gotAcceptSubject, "user-1")
	}
}

func TestCallbackHandler_ServeHTTP_successRedirectsToHydraRedirectTo(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "alice@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	h := &hydralogin.CallbackHandler{Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if got := rec.Header().Get("Location"); got != "https://minerva.example/dashboard" {
		t.Fatalf("Location = %q, want %q", got, "https://minerva.example/dashboard")
	}
	if google.gotCode != "auth-code-abc" {
		t.Fatalf("Google.Exchange code = %q, want %q", google.gotCode, "auth-code-abc")
	}
	if users.gotProvider != "google" {
		t.Fatalf("Users.FindOrCreateByExternalIdentity provider = %q, want %q", users.gotProvider, "google")
	}
	if users.gotProviderSubject != "google-sub-1" {
		t.Fatalf("Users.FindOrCreateByExternalIdentity providerSubject = %q, want %q", users.gotProviderSubject, "google-sub-1")
	}
	if users.gotEmail != "alice@example.com" {
		t.Fatalf("Users.FindOrCreateByExternalIdentity email = %q, want %q", users.gotEmail, "alice@example.com")
	}
	if hydra.gotChallenge != "login-challenge-123" {
		t.Fatalf("Hydra.AcceptLoginRequest challenge = %q, want %q", hydra.gotChallenge, "login-challenge-123")
	}
	if hydra.gotAcceptSubject != "user-1" {
		t.Fatalf("Hydra.AcceptLoginRequest subject = %q, want %q", hydra.gotAcceptSubject, "user-1")
	}
}

func TestCallbackHandler_ServeHTTP_registersBootstrapOperatorWhenEmailMatches(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "operator@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	operators := &fakeOperatorRegistrar{}
	h := &hydralogin.CallbackHandler{
		Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users,
		Operators:              operators,
		BootstrapOperatorEmail: "operator@example.com",
	}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if operators.gotUserID != "user-1" {
		t.Fatalf("Operators.Register userID = %q, want %q", operators.gotUserID, "user-1")
	}
}

func TestCallbackHandler_ServeHTTP_registersBootstrapOperatorMatchingCaseInsensitively(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "Operator@Example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	operators := &fakeOperatorRegistrar{}
	h := &hydralogin.CallbackHandler{
		Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users,
		Operators:              operators,
		BootstrapOperatorEmail: "operator@example.com",
	}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if operators.callCount != 1 {
		t.Fatalf("Operators.Register called %d times, want 1", operators.callCount)
	}
}

func TestCallbackHandler_ServeHTTP_doesNotRegisterOperatorWhenEmailDoesNotMatch(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "alice@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	operators := &fakeOperatorRegistrar{}
	h := &hydralogin.CallbackHandler{
		Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users,
		Operators:              operators,
		BootstrapOperatorEmail: "operator@example.com",
	}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if operators.callCount != 0 {
		t.Fatalf("Operators.Register called %d times, want 0", operators.callCount)
	}
}

func TestCallbackHandler_ServeHTTP_doesNotRegisterOperatorWhenBootstrapEmailUnset(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "alice@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	operators := &fakeOperatorRegistrar{}
	h := &hydralogin.CallbackHandler{Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users, Operators: operators}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if operators.callCount != 0 {
		t.Fatalf("Operators.Register called %d times, want 0", operators.callCount)
	}
}

func TestCallbackHandler_ServeHTTP_stillRedirectsWhenOperatorRegistrationFails(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "operator@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	operators := &fakeOperatorRegistrar{err: errors.New("db unavailable")}
	h := &hydralogin.CallbackHandler{
		Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users,
		Operators:              operators,
		BootstrapOperatorEmail: "operator@example.com",
	}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d (operator registration failure must not block login)", rec.Code, http.StatusFound)
	}
}

func TestCallbackHandler_ServeHTTP_grantsInternalProjectAdminWhenEmailMatches(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "operator@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	projectAdmins := &fakeProjectAdminGranter{}
	h := &hydralogin.CallbackHandler{
		Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users,
		ProjectAdmins:          projectAdmins,
		BootstrapOperatorEmail: "operator@example.com",
	}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if projectAdmins.gotUserID != "user-1" {
		t.Fatalf("ProjectAdmins.Grant userID = %q, want %q", projectAdmins.gotUserID, "user-1")
	}
}

func TestCallbackHandler_ServeHTTP_grantsInternalProjectAdminMatchingCaseInsensitively(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "Operator@Example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	projectAdmins := &fakeProjectAdminGranter{}
	h := &hydralogin.CallbackHandler{
		Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users,
		ProjectAdmins:          projectAdmins,
		BootstrapOperatorEmail: "operator@example.com",
	}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if projectAdmins.callCount != 1 {
		t.Fatalf("ProjectAdmins.Grant called %d times, want 1", projectAdmins.callCount)
	}
}

func TestCallbackHandler_ServeHTTP_grantsPlatformOrganizationMembershipWhenEmailMatches(t *testing.T) {
	// Arrange: ADR-0058's 2026-09-25 追記 2件目 - the bootstrap Operator's
	// own membership in the platform Organization, granted the same way as
	// ProjectAdmins (idempotent, on every matching login).
	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "operator@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	organizationMembers := &fakeOrganizationMembershipGranter{}
	h := &hydralogin.CallbackHandler{
		Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users,
		OrganizationMembers:    organizationMembers,
		BootstrapOperatorEmail: "operator@example.com",
	}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if organizationMembers.gotUserID != "user-1" {
		t.Fatalf("OrganizationMembers.Grant userID = %q, want %q", organizationMembers.gotUserID, "user-1")
	}
}

func TestCallbackHandler_ServeHTTP_doesNotGrantPlatformOrganizationMembershipWhenEmailDoesNotMatch(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "alice@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	organizationMembers := &fakeOrganizationMembershipGranter{}
	h := &hydralogin.CallbackHandler{
		Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users,
		OrganizationMembers:    organizationMembers,
		BootstrapOperatorEmail: "operator@example.com",
	}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if organizationMembers.callCount != 0 {
		t.Fatalf("OrganizationMembers.Grant called %d times, want 0", organizationMembers.callCount)
	}
}

func TestCallbackHandler_ServeHTTP_doesNotGrantPlatformOrganizationMembershipWhenBootstrapEmailUnset(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "alice@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	organizationMembers := &fakeOrganizationMembershipGranter{}
	h := &hydralogin.CallbackHandler{Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users, OrganizationMembers: organizationMembers}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if organizationMembers.callCount != 0 {
		t.Fatalf("OrganizationMembers.Grant called %d times, want 0", organizationMembers.callCount)
	}
}

func TestCallbackHandler_ServeHTTP_stillRedirectsWhenPlatformOrganizationMembershipGrantFails(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "operator@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	organizationMembers := &fakeOrganizationMembershipGranter{err: errors.New("organization service unavailable")}
	h := &hydralogin.CallbackHandler{
		Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users,
		OrganizationMembers:    organizationMembers,
		BootstrapOperatorEmail: "operator@example.com",
	}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d (platform-organization-membership grant failure must not block login)", rec.Code, http.StatusFound)
	}
}

func TestCallbackHandler_ServeHTTP_doesNotGrantInternalProjectAdminWhenEmailDoesNotMatch(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "alice@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	projectAdmins := &fakeProjectAdminGranter{}
	h := &hydralogin.CallbackHandler{
		Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users,
		ProjectAdmins:          projectAdmins,
		BootstrapOperatorEmail: "operator@example.com",
	}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if projectAdmins.callCount != 0 {
		t.Fatalf("ProjectAdmins.Grant called %d times, want 0", projectAdmins.callCount)
	}
}

func TestCallbackHandler_ServeHTTP_doesNotGrantInternalProjectAdminWhenBootstrapEmailUnset(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "alice@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	projectAdmins := &fakeProjectAdminGranter{}
	h := &hydralogin.CallbackHandler{Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users, ProjectAdmins: projectAdmins}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if projectAdmins.callCount != 0 {
		t.Fatalf("ProjectAdmins.Grant called %d times, want 0", projectAdmins.callCount)
	}
}

func TestCallbackHandler_ServeHTTP_stillRedirectsWhenInternalProjectAdminGrantFails(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "operator@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	projectAdmins := &fakeProjectAdminGranter{err: errors.New("db unavailable")}
	h := &hydralogin.CallbackHandler{
		Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users,
		ProjectAdmins:          projectAdmins,
		BootstrapOperatorEmail: "operator@example.com",
	}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d (internal-project-admin grant failure must not block login)", rec.Code, http.StatusFound)
	}
}

func TestCallbackHandler_ServeHTTP_grantsBothOperatorAndInternalProjectAdminOnTheSameLogin(t *testing.T) {
	// Arrange: design doc 10.4's bootstrap login does both at once - a
	// human logging in as IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL becomes both a
	// Platform Operator and admin of the internal Project, independently
	// wired (either can be nil on its own).
	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "operator@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	operators := &fakeOperatorRegistrar{}
	projectAdmins := &fakeProjectAdminGranter{}
	h := &hydralogin.CallbackHandler{
		Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users,
		Operators:              operators,
		ProjectAdmins:          projectAdmins,
		BootstrapOperatorEmail: "operator@example.com",
	}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if operators.callCount != 1 {
		t.Fatalf("Operators.Register called %d times, want 1", operators.callCount)
	}
	if projectAdmins.callCount != 1 {
		t.Fatalf("ProjectAdmins.Grant called %d times, want 1", projectAdmins.callCount)
	}
}

func TestCallbackHandler_ServeHTTP_doesNotBootstrapWhenAnotherOperatorAlreadyExists(t *testing.T) {
	// Arrange: an Operator already exists, so a login through a second IdP that
	// vouches for the bootstrap email must not become an Operator, nor receive
	// the internal-project / platform-organization grants that ride on it.
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "other-sub", Email: "operator@example.com"}}
	operators := &fakeOperatorRegistrar{operatorsAlreadyExist: true}
	projectAdmins := &fakeProjectAdminGranter{}
	orgMembers := &fakeOrganizationMembershipGranter{}
	h := &hydralogin.CallbackHandler{
		Hydra: &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/"}, Providers: oneProvider(google), State: testStateCodec,
		Users: &fakeUserResolver{userID: "user-2"}, Operators: operators, ProjectAdmins: projectAdmins, OrganizationMembers: orgMembers,
		BootstrapOperatorEmail: "operator@example.com",
	}
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, callbackRequest("c"))

	// Assert
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d (the login itself must still complete)", rec.Code, http.StatusFound)
	}
	if projectAdmins.callCount != 0 || orgMembers.callCount != 0 {
		t.Fatalf("grants ran for a non-operator: projectAdmins=%d orgMembers=%d, want 0", projectAdmins.callCount, orgMembers.callCount)
	}
}
