package hydralogin_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

const (
	testInternalProjectID = "00000000-0000-0000-0000-000000000000"
)

type recordingAudit struct {
	mu     sync.Mutex
	events []auditlog.Event
}

func (r *recordingAudit) Record(_ context.Context, e auditlog.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *recordingAudit) all() []auditlog.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]auditlog.Event(nil), r.events...)
}

type manualClock struct{ now time.Time }

func (c *manualClock) Now() time.Time          { return c.now }
func (c *manualClock) advance(d time.Duration) { c.now = c.now.Add(d) }

func newClock() *manualClock {
	return &manualClock{now: time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)}
}

func newLoginAudit(t *testing.T, rec auditlog.Recorder, opts hydralogin.LoginAuditOptions) *hydralogin.LoginAudit {
	t.Helper()
	audit, err := hydralogin.NewLoginAudit(rec, testInternalProjectID, opts)
	if err != nil {
		t.Fatalf("NewLoginAudit: %v", err)
	}
	return audit
}

func metadataOf(t *testing.T, e auditlog.Event) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(e.Metadata), &m); err != nil {
		t.Fatalf("metadata %q is not JSON: %v", e.Metadata, err)
	}
	return m
}

func serveCallback(h *hydralogin.CallbackHandler) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, callbackRequest("auth-code-abc"))
	return rec
}

func aliceIdentity() *fakeProvider {
	return &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "alice@example.com"}}
}

func TestNewLoginAudit_rejectsAnInvalidScopeOrNoRecorder(t *testing.T) {
	// Arrange
	rec := &recordingAudit{}
	cases := map[string]struct {
		recorder  auditlog.Recorder
		projectID string
	}{
		"empty project id":   {rec, ""},
		"non-uuid projectid": {rec, "not-a-uuid"},
		"nil recorder":       {nil, testInternalProjectID},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			audit, err := hydralogin.NewLoginAudit(tc.recorder, tc.projectID, hydralogin.LoginAuditOptions{})

			// Assert
			if err == nil || audit != nil {
				t.Fatalf("NewLoginAudit = (%v, %v), want an error and no audit", audit, err)
			}
		})
	}
}

func TestCallbackHandler_audit_successRecordsLoginUnderThePlatformScope(t *testing.T) {
	// Arrange
	rec := &recordingAudit{}
	h := &hydralogin.CallbackHandler{
		Hydra:     &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"},
		Providers: oneProvider(aliceIdentity()), State: testStateCodec,
		Users: &fakeUserResolver{userID: "user-1"},
		Audit: newLoginAudit(t, rec, hydralogin.LoginAuditOptions{}),
	}

	// Act
	resp := serveCallback(h)

	// Assert
	if resp.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", resp.Code, http.StatusFound)
	}
	events := rec.all()
	if len(events) != 1 {
		t.Fatalf("recorded %d events, want exactly the login: %+v", len(events), events)
	}
	e := events[0]
	if e.ProjectID != testInternalProjectID || e.ActorType != auditlog.ActorUser || e.ActorID != "user-1" ||
		e.Action != "iam.users.login" || e.ResourceType != "user" || e.ResourceID != "user-1" ||
		e.Outcome != auditlog.OutcomeSuccess {
		t.Fatalf("event = %+v, want a successful iam.users.login by user-1 in the platform scope", e)
	}
	if got := metadataOf(t, e)["provider"]; got != "google" {
		t.Fatalf("metadata provider = %v, want google", got)
	}
}

func TestCallbackHandler_audit_firstLoginRecordsTheProvisioningBeforeTheLogin(t *testing.T) {
	// Arrange
	rec := &recordingAudit{}
	h := &hydralogin.CallbackHandler{
		Hydra:     &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"},
		Providers: oneProvider(aliceIdentity()), State: testStateCodec,
		Users: &fakeUserResolver{userID: "user-1", created: true},
		Audit: newLoginAudit(t, rec, hydralogin.LoginAuditOptions{}),
	}

	// Act
	serveCallback(h)

	// Assert
	events := rec.all()
	if len(events) != 2 {
		t.Fatalf("recorded %d events, want the provisioning then the login: %+v", len(events), events)
	}
	if events[0].Action != "iam.users.provision" || events[0].Outcome != auditlog.OutcomeSuccess ||
		events[0].ActorID != "user-1" || events[0].ResourceID != "user-1" {
		t.Fatalf("first event = %+v, want a successful iam.users.provision of user-1", events[0])
	}
	if got := metadataOf(t, events[0])["provider"]; got != "google" {
		t.Fatalf("provision metadata provider = %v, want google", got)
	}
	if events[1].Action != "iam.users.login" {
		t.Fatalf("second event action = %q, want iam.users.login", events[1].Action)
	}
}

func TestCallbackHandler_audit_returningUserIsNotRecordedAsProvisioned(t *testing.T) {
	// Arrange
	rec := &recordingAudit{}
	h := &hydralogin.CallbackHandler{
		Hydra:     &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"},
		Providers: oneProvider(aliceIdentity()), State: testStateCodec,
		Users: &fakeUserResolver{userID: "user-1", created: false},
		Audit: newLoginAudit(t, rec, hydralogin.LoginAuditOptions{}),
	}

	// Act
	serveCallback(h)

	// Assert
	for _, e := range rec.all() {
		if e.Action == "iam.users.provision" {
			t.Fatalf("a returning user was recorded as provisioned: %+v", e)
		}
	}
}

func TestCallbackHandler_audit_failuresAreRecordedWithTheirOutcomeAndActor(t *testing.T) {
	cases := []struct {
		name       string
		hydra      *fakeHydraAdmin
		google     *fakeProvider
		users      *fakeUserResolver
		wantStatus int
		wantOutco  auditlog.Outcome
		wantActor  string
		wantReason string
	}{
		{
			name:       "google rejects the code",
			hydra:      &fakeHydraAdmin{},
			google:     &fakeProvider{exchangeErr: errors.New("invalid_grant")},
			users:      &fakeUserResolver{},
			wantStatus: http.StatusBadGateway,
			wantOutco:  auditlog.OutcomeDenied,
			wantActor:  hydralogin.AnonymousActorID,
			wantReason: "identity_provider_rejected",
		},
		{
			name:       "the user cannot be resolved",
			hydra:      &fakeHydraAdmin{},
			google:     aliceIdentity(),
			users:      &fakeUserResolver{err: errors.New("db unavailable")},
			wantStatus: http.StatusInternalServerError,
			wantOutco:  auditlog.OutcomeError,
			wantActor:  hydralogin.AnonymousActorID,
			wantReason: "user_resolution_failed",
		},
		{
			name:       "hydra does not accept the login",
			hydra:      &fakeHydraAdmin{acceptErr: errors.New("hydra unreachable")},
			google:     aliceIdentity(),
			users:      &fakeUserResolver{userID: "user-1"},
			wantStatus: http.StatusBadGateway,
			wantOutco:  auditlog.OutcomeError,
			wantActor:  "user-1",
			wantReason: "login_accept_failed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			rec := &recordingAudit{}
			h := &hydralogin.CallbackHandler{
				Hydra: tc.hydra, Providers: oneProvider(tc.google), State: testStateCodec, Users: tc.users,
				Audit: newLoginAudit(t, rec, hydralogin.LoginAuditOptions{}),
			}

			// Act
			resp := serveCallback(h)

			// Assert
			if resp.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (recording must not change the response)", resp.Code, tc.wantStatus)
			}
			events := rec.all()
			if len(events) != 1 {
				t.Fatalf("recorded %d events, want the failed login: %+v", len(events), events)
			}
			e := events[0]
			if e.Action != "iam.users.login" || e.Outcome != tc.wantOutco || e.ActorType != auditlog.ActorUser ||
				e.ActorID != tc.wantActor || e.ProjectID != testInternalProjectID {
				t.Fatalf("event = %+v, want a %s iam.users.login by %q in the platform scope", e, tc.wantOutco, tc.wantActor)
			}
			if got := metadataOf(t, e)["reason"]; got != tc.wantReason {
				t.Fatalf("metadata reason = %v, want %q", got, tc.wantReason)
			}
		})
	}
}

func TestCallbackHandler_audit_aFailedAcceptStillRecordsTheProvisioning(t *testing.T) {
	// Arrange
	rec := &recordingAudit{}
	h := &hydralogin.CallbackHandler{
		Hydra:     &fakeHydraAdmin{acceptErr: errors.New("hydra unreachable")},
		Providers: oneProvider(aliceIdentity()), State: testStateCodec,
		Users: &fakeUserResolver{userID: "user-1", created: true},
		Audit: newLoginAudit(t, rec, hydralogin.LoginAuditOptions{}),
	}

	// Act
	serveCallback(h)

	// Assert: the User was created whether or not the login then completed.
	var actions []string
	for _, e := range rec.all() {
		actions = append(actions, e.Action)
	}
	if got := strings.Join(actions, ","); got != "iam.users.provision,iam.users.login" {
		t.Fatalf("recorded actions = %q, want iam.users.provision,iam.users.login", got)
	}
}

func TestCallbackHandler_audit_aRequestWithoutCodeOrStateIsNotALoginAttempt(t *testing.T) {
	// Arrange
	rec := &recordingAudit{}
	h := &hydralogin.CallbackHandler{
		Hydra: &fakeHydraAdmin{}, Providers: oneProvider(aliceIdentity()), State: testStateCodec, Users: &fakeUserResolver{},
		Audit: newLoginAudit(t, rec, hydralogin.LoginAuditOptions{}),
	}

	// Act
	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/iam/login/callback", nil))

	// Assert
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", resp.Code, http.StatusBadRequest)
	}
	if events := rec.all(); len(events) != 0 {
		t.Fatalf("recorded %+v, want nothing for a request that is not a login attempt", events)
	}
}

func TestCallbackHandler_audit_failureEventsAreRateLimitedAndReportWhatWasSuppressed(t *testing.T) {
	// Arrange: an unauthenticated caller can make failures at will, so the budget
	// for them is small: 2 events burst, then 1 per second.
	clock := newClock()
	rec := &recordingAudit{}
	h := &hydralogin.CallbackHandler{
		Hydra:     &fakeHydraAdmin{},
		Providers: oneProvider(&fakeProvider{exchangeErr: errors.New("invalid_grant")}), State: testStateCodec,
		Users: &fakeUserResolver{},
		Audit: newLoginAudit(t, rec, hydralogin.LoginAuditOptions{
			FailureEventsPerSecond: 1, FailureBurst: 2, Now: clock.Now,
		}),
	}

	// Act: five failures in the same instant, then one after the budget refills.
	for range 5 {
		serveCallback(h)
	}
	if got := len(rec.all()); got != 2 {
		t.Fatalf("recorded %d failure events from a burst of 5, want the burst budget of 2", got)
	}
	clock.advance(time.Second)
	serveCallback(h)

	// Assert
	events := rec.all()
	if len(events) != 3 {
		t.Fatalf("recorded %d events after the budget refilled, want 3", len(events))
	}
	if _, ok := metadataOf(t, events[0])["suppressed_before"]; ok {
		t.Fatalf("the first event claims suppressed failures: %s", events[0].Metadata)
	}
	if got := metadataOf(t, events[2])["suppressed_before"]; got != float64(3) {
		t.Fatalf("suppressed_before = %v, want 3 (the failures dropped since the last recorded one)", got)
	}
}

func TestCallbackHandler_audit_aFailureFloodDoesNotHideSuccessfulLogins(t *testing.T) {
	// Arrange: exhaust the failure budget, then log in successfully.
	clock := newClock()
	rec := &recordingAudit{}
	audit := newLoginAudit(t, rec, hydralogin.LoginAuditOptions{FailureEventsPerSecond: 1, FailureBurst: 1, Now: clock.Now})
	failing := &hydralogin.CallbackHandler{
		Hydra: &fakeHydraAdmin{}, Users: &fakeUserResolver{}, Audit: audit,
		Providers: oneProvider(&fakeProvider{exchangeErr: errors.New("invalid_grant")}), State: testStateCodec,
	}
	succeeding := &hydralogin.CallbackHandler{
		Hydra: &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}, Providers: oneProvider(aliceIdentity()), State: testStateCodec,
		Users: &fakeUserResolver{userID: "user-1", created: true}, Audit: audit,
	}
	for range 3 {
		serveCallback(failing)
	}

	// Act
	serveCallback(succeeding)

	// Assert
	var actions []string
	for _, e := range rec.all() {
		actions = append(actions, e.Action+":"+string(e.Outcome))
	}
	want := "iam.users.login:denied,iam.users.provision:success,iam.users.login:success"
	if got := strings.Join(actions, ","); got != want {
		t.Fatalf("recorded %q, want %q (successes and provisioning are never rate limited)", got, want)
	}
}

func TestCallbackHandler_audit_neverRecordsWhatAnAttackerOrTheIdentityProviderSupplied(t *testing.T) {
	// Arrange: the code and state come from the request; the subject and email are
	// personal data the audit trail does not need.
	rec := &recordingAudit{}
	audit := newLoginAudit(t, rec, hydralogin.LoginAuditOptions{})
	handlers := []*hydralogin.CallbackHandler{
		{Hydra: &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}, Providers: oneProvider(aliceIdentity()), State: testStateCodec, Users: &fakeUserResolver{userID: "user-1", created: true}, Audit: audit},
		{Hydra: &fakeHydraAdmin{}, Providers: oneProvider(&fakeProvider{exchangeErr: errors.New("invalid_grant auth-code-abc")}), State: testStateCodec, Users: &fakeUserResolver{}, Audit: audit},
		{Hydra: &fakeHydraAdmin{}, Providers: oneProvider(aliceIdentity()), State: testStateCodec, Users: &fakeUserResolver{err: errors.New("db unavailable")}, Audit: audit},
	}

	// Act
	for _, h := range handlers {
		serveCallback(h)
	}

	// Assert
	for _, e := range rec.all() {
		encoded, err := json.Marshal(e)
		if err != nil {
			t.Fatalf("marshal event: %v", err)
		}
		for _, secret := range []string{"auth-code-abc", "login-challenge-123", "google-sub-1", "alice@example.com", "invalid_grant"} {
			if strings.Contains(string(encoded), secret) {
				t.Fatalf("event %s contains %q", encoded, secret)
			}
		}
	}
}
