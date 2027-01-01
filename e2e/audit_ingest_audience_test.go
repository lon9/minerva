package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/tokenverify"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

// clientCredentialsToken runs Hydra's client_credentials grant for audience
// and reports the outcome instead of failing the test, so callers can assert
// a refusal. token is empty unless status is 200.
func (h *platformStatusHarness) clientCredentialsToken(t *testing.T, clientID, clientSecret, audience string) (token string, status int) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, h.hydra.PublicBaseURL+"/oauth2/token", strings.NewReader(url.Values{
		"grant_type": {"client_credentials"},
		"audience":   {audience},
	}.Encode()))
	if err != nil {
		t.Fatalf("build client_credentials request: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(url.QueryEscape(clientID), url.QueryEscape(clientSecret))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("client_credentials grant: %v", err)
	}
	defer resp.Body.Close()

	var body struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode client_credentials response: %v", err)
	}
	return body.AccessToken, resp.StatusCode
}

func accessTokenAudience(t *testing.T, token string) []string {
	t.Helper()
	claims := jwt.MapClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(token, claims); err != nil {
		t.Fatalf("parse access token: %v", err)
	}
	aud, err := claims.GetAudience()
	if err != nil {
		t.Fatalf("read aud claim: %v", err)
	}
	return aud
}

// TestAuditIngestAudience_GrantedOnlyToTrustedServicesAndUsableOnlyAgainstTheWriter
// covers ADR-0050 Decision 5 against a real Hydra: the dedicated audience is
// requestable only by registered trusted system services (registering grants
// it, revoking removes it, a tenant's service account never gets it), a token
// for it is accepted by the writer's verifier and refused by IAM Admin's
// ForwardAuth, and a gateway token is refused by the writer's verifier.
func TestAuditIngestAudience_GrantedOnlyToTrustedServicesAndUsableOnlyAgainstTheWriter(t *testing.T) {
	h := startPlatformStatusHarness(t)
	ctx := context.Background()
	const ingest = hydralogin.AuditIngestAudience

	operatorToken := driveLoginFlowTokens(t, h.hydra, h.iamAdminBaseURL, "openid").AccessToken
	trustedID, trustedClientID, trustedSecret := h.createServiceAccount(t, "project-service")
	// A tenant can name its own service account exactly like a trusted one.
	_, tenantClientID, tenantSecret := h.createServiceAccount(t, platformStatusTrustedName)

	// The writer's verifier, built the way cmd/audit-writer builds it.
	writerVerifier, err := tokenverify.NewJWKSVerifier(ctx, h.hydra.PublicBaseURL+"/.well-known/jwks.json", h.hydra.Issuer, ingest)
	if err != nil {
		t.Fatalf("build writer verifier: %v", err)
	}
	register := func() {
		t.Helper()
		if _, err := h.platform.RegisterTrustedSystemService(connecttest.ClientRequest(ctx, bearer(&iamv1.RegisterTrustedSystemServiceRequest{
			ServiceAccountId: trustedID, ServiceName: platformStatusTrustedName,
		}, operatorToken))); err != nil {
			t.Fatalf("RegisterTrustedSystemService: %v", err)
		}
	}

	// Before registration nobody can obtain the ingest audience.
	if _, status := h.clientCredentialsToken(t, trustedClientID, trustedSecret, ingest); status == http.StatusOK {
		t.Fatalf("an unregistered service account obtained an %s token", ingest)
	}

	// Act: an Operator registers the service.
	register()

	// Assert: the trusted service gets a token for exactly the ingest
	// audience, carrying the claims the writer's interceptor requires.
	ingestToken, status := h.clientCredentialsToken(t, trustedClientID, trustedSecret, ingest)
	if status != http.StatusOK {
		t.Fatalf("registered trusted service could not obtain an %s token (status %d)", ingest, status)
	}
	if aud := accessTokenAudience(t, ingestToken); !slices.Equal(aud, []string{ingest}) {
		t.Errorf("ingest token aud = %v, want only [%s]", aud, ingest)
	}
	identity, err := writerVerifier.VerifyIdentity(ingestToken)
	if err != nil {
		t.Fatalf("writer verifier rejected the trusted service's ingest token: %v", err)
	}
	if !identity.TrustedSystemService || identity.ServiceName != platformStatusTrustedName {
		t.Errorf("writer sees identity %+v, want trusted_system_service with service_name %q", identity, platformStatusTrustedName)
	}

	// Assert: a tenant service account never gets the audience, even one
	// named exactly like the trusted service.
	if _, status := h.clientCredentialsToken(t, tenantClientID, tenantSecret, ingest); status == http.StatusOK {
		t.Errorf("a tenant service account obtained an %s token", ingest)
	}

	// Assert: audience separation in both directions.
	gatewayToken, status := h.clientCredentialsToken(t, trustedClientID, trustedSecret, e2eAudience)
	if status != http.StatusOK {
		t.Fatalf("registered trusted service lost its gateway audience (status %d)", status)
	}
	if _, err := writerVerifier.VerifyIdentity(gatewayToken); err == nil {
		t.Error("the writer's verifier accepted a gateway token")
	}
	_, err = h.platform.ListTrustedSystemServices(connecttest.ClientRequest(ctx, bearer(&iamv1.ListTrustedSystemServicesRequest{PageSize: 10}, ingestToken)))
	requireConnectCode(t, err, connect.CodeUnauthenticated)

	// Assert: the sender library's own token source obtains a working token.
	creds := auditlog.NewIngestCredentials(ctx, h.hydra.PublicBaseURL+"/oauth2/token", trustedClientID, trustedSecret)
	md, err := creds.GetRequestMetadata(ctx)
	if err != nil {
		t.Fatalf("auditlog.NewIngestCredentials: %v", err)
	}
	if _, err := writerVerifier.VerifyIdentity(strings.TrimPrefix(md["authorization"], "Bearer ")); err != nil {
		t.Errorf("writer verifier rejected the token from auditlog.NewIngestCredentials: %v", err)
	}

	// Act: registering again is the upgrade path and must be harmless.
	register()
	if _, status := h.clientCredentialsToken(t, trustedClientID, trustedSecret, ingest); status != http.StatusOK {
		t.Errorf("re-registering broke the ingest audience (status %d)", status)
	}

	// Act: the Operator revokes the service.
	if _, err := h.platform.RevokeTrustedSystemService(connecttest.ClientRequest(ctx, bearer(&iamv1.RevokeTrustedSystemServiceRequest{
		ServiceAccountId: trustedID,
	}, operatorToken))); err != nil {
		t.Fatalf("RevokeTrustedSystemService: %v", err)
	}

	// Assert: the ingest audience is gone, the gateway audience is kept.
	if _, status := h.clientCredentialsToken(t, trustedClientID, trustedSecret, ingest); status == http.StatusOK {
		t.Errorf("a revoked service still obtained an %s token", ingest)
	}
	if _, status := h.clientCredentialsToken(t, trustedClientID, trustedSecret, e2eAudience); status != http.StatusOK {
		t.Errorf("revoking removed the gateway audience too (status %d)", status)
	}
}
