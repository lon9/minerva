package hydralogin_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

const jwtBearerGrant = "urn:ietf:params:oauth:grant-type:jwt-bearer"

type fakeWorkloadBindings struct {
	// byKey maps issuer+"|"+subject to the binding, like the real
	// (issuer, subject) unique key.
	byKey map[string]repo.WorkloadIdentityBinding
	err   error
	got   [][2]string
}

func bindingsOf(bs ...repo.WorkloadIdentityBinding) *fakeWorkloadBindings {
	f := &fakeWorkloadBindings{byKey: map[string]repo.WorkloadIdentityBinding{}}
	for _, b := range bs {
		f.byKey[b.Issuer+"|"+b.Subject] = b
	}
	return f
}

func (f *fakeWorkloadBindings) GetByIssuerSubject(_ context.Context, issuer, subject string) (repo.WorkloadIdentityBinding, error) {
	f.got = append(f.got, [2]string{issuer, subject})
	if f.err != nil {
		return repo.WorkloadIdentityBinding{}, f.err
	}
	b, ok := f.byKey[issuer+"|"+subject]
	if !ok {
		return repo.WorkloadIdentityBinding{}, repo.ErrNotFound
	}
	return b, nil
}

const testIssuer = "https://oidc.cluster-a.example"

// unsignedAssertion builds an assertion-shaped string. The hook never checks
// the signature: Hydra already verified it against the issuer's trust grant
// before calling the hook, so only the iss claim is read.
func unsignedAssertion(claims map[string]any) string {
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	return enc(map[string]any{"alg": "RS256"}) + "." + enc(claims) + ".sig"
}

// jwtBearerHookBody models Hydra's token hook payload for an RFC 7523 grant as
// a real Hydra sends it (confirmed in e2e/workload_identity_jwt_bearer_test.go):
// the trusted assertion's `sub` arrives as session.id_token.subject, and the
// presented assertion itself as request.payload.assertion. There is no
// top-level session.subject and no issuer field.
func jwtBearerHookBody(t *testing.T, subject string, payload map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"request": map[string]any{"client_id": "iam-exchanger", "grant_types": []string{jwtBearerGrant}, "payload": payload},
		"session": map[string]any{"id_token": map[string]any{"subject": subject}},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func assertionPayload(issuer, subject string) map[string]any {
	return map[string]any{"assertion": []string{unsignedAssertion(map[string]any{"iss": issuer, "sub": subject})}}
}

func newWorkloadHandler(bindings *fakeWorkloadBindings) *hydralogin.TokenHookHandler {
	h := newTokenHookHandler(&fakeHydraTokenHookAccounts{})
	h.WorkloadBindings = bindings
	return h
}

func TestTokenHookHandler_jwtBearerGrantResolvesBoundServiceAccount(t *testing.T) {
	// Arrange
	subject := "system:serviceaccount:tenant-a:api"
	bindings := bindingsOf(repo.WorkloadIdentityBinding{ServiceAccountID: "sa-uuid-9", Issuer: testIssuer, Subject: subject})
	h := newWorkloadHandler(bindings)

	// Act
	rec := serveTokenHook(t, h, jwtBearerHookBody(t, subject, assertionPayload(testIssuer, subject)))

	// Assert
	claims := decodeAccessTokenClaims(t, rec)
	if claims["principal_type"] != "service_account" || claims["principal_id"] != "sa-uuid-9" {
		t.Fatalf("claims = %v, want service_account/sa-uuid-9", claims)
	}
	if len(bindings.got) != 1 || bindings.got[0] != [2]string{testIssuer, subject} {
		t.Fatalf("GetByIssuerSubject calls = %v, want [(%q, %q)]", bindings.got, testIssuer, subject)
	}
}

func TestTokenHookHandler_jwtBearerGrantSeparatesTheSameSubjectAcrossIssuers(t *testing.T) {
	// Arrange: orchestrator runs under the same SA name in every cluster, so
	// the subject alone is ambiguous; the issuer tells the clusters apart.
	const subject = "system:serviceaccount:orchestrator:orchestrator"
	bindings := bindingsOf(
		repo.WorkloadIdentityBinding{ServiceAccountID: "sa-a", Issuer: "https://oidc.a.example", Subject: subject},
		repo.WorkloadIdentityBinding{ServiceAccountID: "sa-b", Issuer: "https://oidc.b.example", Subject: subject},
	)
	h := newWorkloadHandler(bindings)

	// Act
	rec := serveTokenHook(t, h, jwtBearerHookBody(t, subject, assertionPayload("https://oidc.b.example", subject)))

	// Assert
	if got := decodeAccessTokenClaims(t, rec)["principal_id"]; got != "sa-b" {
		t.Fatalf("principal_id = %v, want sa-b (the binding of the presenting cluster)", got)
	}
}

func TestTokenHookHandler_jwtBearerGrantAppliesTrustedSystemServiceClaims(t *testing.T) {
	// Arrange
	name := "notification-worker"
	subject := "system:serviceaccount:ns:sa"
	h := newWorkloadHandler(bindingsOf(repo.WorkloadIdentityBinding{ServiceAccountID: "sa-uuid-9", Issuer: testIssuer, Subject: subject}))
	h.TrustedServices = &fakeTokenHookTrustedServices{registered: true, service: repo.TrustedSystemService{ServiceName: &name}}

	// Act
	rec := serveTokenHook(t, h, jwtBearerHookBody(t, subject, assertionPayload(testIssuer, subject)))

	// Assert
	claims := decodeAccessTokenClaims(t, rec)
	if claims["trusted_system_service"] != true || claims["service_name"] != name {
		t.Fatalf("claims = %v, want trusted_system_service/service_name for the bound ServiceAccount", claims)
	}
}

func TestTokenHookHandler_jwtBearerGrantRejects(t *testing.T) {
	const subject = "system:serviceaccount:ns:sa"
	bound := func() *fakeWorkloadBindings {
		return bindingsOf(repo.WorkloadIdentityBinding{ServiceAccountID: "sa-1", Issuer: testIssuer, Subject: subject})
	}
	tests := []struct {
		name    string
		handler func() *hydralogin.TokenHookHandler
		subject string
		payload map[string]any
	}{
		{
			name:    "no binding for the subject",
			handler: func() *hydralogin.TokenHookHandler { return newWorkloadHandler(bindingsOf()) },
			subject: subject, payload: assertionPayload(testIssuer, subject),
		},
		{
			// Bound under cluster A must not resolve for a token from cluster B.
			name:    "subject bound only under a different issuer",
			handler: func() *hydralogin.TokenHookHandler { return newWorkloadHandler(bound()) },
			subject: subject, payload: assertionPayload("https://oidc.other.example", subject),
		},
		{
			name: "binding lookup fails",
			handler: func() *hydralogin.TokenHookHandler {
				return newWorkloadHandler(&fakeWorkloadBindings{err: errors.New("db down")})
			},
			subject: subject, payload: assertionPayload(testIssuer, subject),
		},
		{
			name:    "empty subject",
			handler: func() *hydralogin.TokenHookHandler { return newWorkloadHandler(bound()) },
			subject: "", payload: assertionPayload(testIssuer, ""),
		},
		{
			name:    "no assertion in the payload",
			handler: func() *hydralogin.TokenHookHandler { return newWorkloadHandler(bound()) },
			subject: subject, payload: map[string]any{},
		},
		{
			name:    "assertion is not a JWT",
			handler: func() *hydralogin.TokenHookHandler { return newWorkloadHandler(bound()) },
			subject: subject, payload: map[string]any{"assertion": []string{"not-a-jwt"}},
		},
		{
			name:    "assertion has no iss",
			handler: func() *hydralogin.TokenHookHandler { return newWorkloadHandler(bound()) },
			subject: subject, payload: assertionPayload("", subject),
		},
		{
			// A deployment without workload bindings wired must never fall
			// through to treating the K8s subject as a user id.
			name:    "workload bindings not configured",
			handler: func() *hydralogin.TokenHookHandler { return newTokenHookHandler(&fakeHydraTokenHookAccounts{}) },
			subject: subject, payload: assertionPayload(testIssuer, subject),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			body := jwtBearerHookBody(t, tt.subject, tt.payload)
			req := httptest.NewRequest(http.MethodPost, "/iam/token-hook", bytes.NewReader(body))
			rec := httptest.NewRecorder()

			// Act
			tt.handler().ServeHTTP(rec, req)

			// Assert
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want %d, body=%s", rec.Code, http.StatusForbidden, rec.Body.String())
			}
		})
	}
}
