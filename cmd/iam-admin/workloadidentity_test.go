package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"
	"github.com/lon9/minerva/pkg/platformtls/platformtlstest"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/iam/v1/iamv1connect"
	"github.com/lon9/minerva/services/iam/workloadidentity"
)

// staticClusters is a fixed cluster list standing in for Project Service.
type staticClusters []workloadidentity.ClusterIssuer

func (s staticClusters) ListClusterIssuers(context.Context) ([]workloadidentity.ClusterIssuer, error) {
	return s, nil
}

func registryOf(clusters ...workloadidentity.ClusterIssuer) *workloadidentity.IssuerRegistry {
	return workloadidentity.NewIssuerRegistry(staticClusters(clusters), nil, workloadidentity.AllowInsecureJWKS())
}

type fakeBindingRepo struct{ binding repo.WorkloadIdentityBinding }

func (f fakeBindingRepo) GetByIssuerSubject(_ context.Context, issuer, subject string) (repo.WorkloadIdentityBinding, error) {
	if issuer != f.binding.Issuer || subject != f.binding.Subject {
		return repo.WorkloadIdentityBinding{}, repo.ErrNotFound
	}
	return f.binding, nil
}

func (fakeBindingRepo) Create(context.Context, string, string, string, string) (repo.WorkloadIdentityBinding, error) {
	panic("unused")
}
func (fakeBindingRepo) GetByID(context.Context, string) (repo.WorkloadIdentityBinding, error) {
	panic("unused")
}
func (fakeBindingRepo) ListByProject(context.Context, string) ([]repo.WorkloadIdentityBinding, error) {
	return nil, nil
}

func (fakeBindingRepo) ListByServiceAccount(context.Context, string) ([]repo.WorkloadIdentityBinding, error) {
	panic("unused")
}
func (f fakeBindingRepo) ListByIssuer(_ context.Context, issuer string) ([]repo.WorkloadIdentityBinding, error) {
	if issuer != f.binding.Issuer {
		return nil, nil
	}
	return []repo.WorkloadIdentityBinding{f.binding}, nil
}
func (fakeBindingRepo) SetHydraGrantID(context.Context, string, string) error { panic("unused") }
func (fakeBindingRepo) Delete(context.Context, string) error                  { panic("unused") }

func TestNewWorkloadIdentityBindingOption_IsNilWhenApplicationPlatformIsNotConfigured(t *testing.T) {
	// Arrange
	cfg := config{}

	// Act
	opt, err := newWorkloadIdentityBindingOption(context.Background(), cfg, fakeBindingRepo{}, http.DefaultClient, registryOf())

	// Assert
	if err != nil {
		t.Fatalf("newWorkloadIdentityBindingOption: %v", err)
	}
	if opt != nil {
		t.Fatal("option is non-nil, want nil so the binding RPCs stay Unimplemented")
	}
}

func TestNewWorkloadIdentityBindingOption_IsSetWhenApplicationPlatformIsConfigured(t *testing.T) {
	// Arrange: dialing is lazy, so an unreachable address still builds the option.
	cfg := config{
		ApplicationPlatformAddr: "127.0.0.1:1",
		HydraPublicURL:          "http://hydra:4444",
		HydraAdminURL:           "http://hydra:4445",
		HydraClientID:           "iam-admin",
		HydraClientSecret:       "s3cret",
		WorkloadIdentity: workloadIdentityConfig{
			ProjectPlatformAddr: "127.0.0.1:2", Audience: "minerva-workload",
		},
	}

	// Act
	opt, err := newWorkloadIdentityBindingOption(context.Background(), cfg, fakeBindingRepo{}, http.DefaultClient, registryOf())

	// Assert
	if err != nil {
		t.Fatalf("newWorkloadIdentityBindingOption: %v", err)
	}
	if opt == nil {
		t.Fatal("option is nil, want WithWorkloadIdentityBindings")
	}
}

func TestNewWorkloadIdentityHandler_ReturnsNilWhenDisabled(t *testing.T) {
	server := newWorkloadIdentityServer(config{}, fakeBindingRepo{}, http.DefaultClient, nil, nil)

	if server != nil {
		t.Errorf("got %v, want nil when workload identity is not configured", server)
	}
}

// TestNewWorkloadIdentityHandler_ExchangesWithoutBearerToken proves the wired
// endpoint serves a real projected token end to end (JWKS fetch, signature and
// claim checks, binding lookup, Hydra JWT Bearer grant) and, unlike the rest
// of IAM Admin, needs no Authorization header.
func TestNewWorkloadIdentityHandler_ExchangesWithoutBearerToken(t *testing.T) {
	// Arrange
	const (
		issuer   = "https://kubernetes.default.svc"
		subject  = "system:serviceaccount:tenant:web"
		audience = "minerva-platform"
	)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": "k1", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(jwks.Close)

	var gotAssertion, gotBasicUser string
	hydra := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotAssertion = r.PostForm.Get("assertion")
		gotBasicUser, _, _ = r.BasicAuth()
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "minerva-access-token", "expires_in": 900})
	}))
	t.Cleanup(hydra.Close)

	projected := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer: issuer, Subject: subject, Audience: jwt.ClaimStrings{audience},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	})
	projected.Header["kid"] = "k1"
	projectedToken, err := projected.SignedString(key)
	if err != nil {
		t.Fatalf("sign projected token: %v", err)
	}

	cfg := config{
		HydraPublicURL: hydra.URL,
		WorkloadIdentity: workloadIdentityConfig{
			ProjectPlatformAddr: "unused", Audience: audience,
			ClientID: "exchanger", ClientSecret: "shh",
		},
	}
	bindings := fakeBindingRepo{binding: repo.WorkloadIdentityBinding{
		ServiceAccountID: "sa-1", Issuer: issuer, Subject: subject, Audience: audience,
	}}
	audit := &auditlogtest.Recorder{}
	server := newWorkloadIdentityServer(cfg, bindings, http.DefaultClient, registryOf(workloadidentity.ClusterIssuer{ClusterID: "default", Issuer: issuer, JWKSURL: jwks.URL}), audit)
	if server == nil {
		t.Fatal("server is nil, want an exchange server")
	}
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server, connecthttp.WithReadMaxBytes(workloadIdentityMaxRequestBytes))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client := iamv1connect.NewIamWorkloadIdentityServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, srv.URL, connecthttp.WithReadMaxBytes(0))))

	// Act
	resp, err := client.ExchangeWorkloadIdentityToken(context.Background(),
		&iamv1.ExchangeWorkloadIdentityTokenRequest{ProjectedToken: projectedToken})

	// Assert
	if err != nil {
		t.Fatalf("ExchangeWorkloadIdentityToken: %v", err)
	}
	if resp.GetAccessToken() != "minerva-access-token" || resp.GetExpiresInSeconds() != 900 {
		t.Errorf("response = %+v, want minerva-access-token / 900", resp)
	}
	if gotAssertion != projectedToken {
		t.Error("Hydra did not receive the projected token as the JWT Bearer assertion")
	}
	if len(audit.Events) != 1 || audit.Events[0].Action != workloadidentity.AuditActionExchange || audit.Events[0].ActorID != "sa-1" || audit.Events[0].ProjectID != internalServiceAccountProjectID {
		t.Errorf("audit events = %+v, want one exchange event for sa-1 in the platform scope", audit.Events)
	}
	if gotBasicUser != "exchanger" {
		t.Errorf("Hydra basic auth user = %q, want exchanger", gotBasicUser)
	}
}

func TestNewWorkloadIdentityHandler_RejectsTokenFromAnotherAudience(t *testing.T) {
	// Arrange: a token whose aud is not the platform audience must never reach Hydra.
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": "k1", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(jwks.Close)
	hydraCalled := false
	hydra := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hydraCalled = true }))
	t.Cleanup(hydra.Close)

	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer: "https://kubernetes.default.svc", Subject: "system:serviceaccount:tenant:web",
		Audience:  jwt.ClaimStrings{"https://kubernetes.default.svc"},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	})
	tok.Header["kid"] = "k1"
	signed, _ := tok.SignedString(key)

	cfg := config{HydraPublicURL: hydra.URL, WorkloadIdentity: workloadIdentityConfig{
		ProjectPlatformAddr: "unused", Audience: "minerva-platform",
		ClientID: "exchanger", ClientSecret: "shh",
	}}
	server := newWorkloadIdentityServer(cfg, fakeBindingRepo{}, http.DefaultClient,
		registryOf(workloadidentity.ClusterIssuer{ClusterID: "default", Issuer: "https://kubernetes.default.svc", JWKSURL: jwks.URL}), nil)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server, connecthttp.WithReadMaxBytes(workloadIdentityMaxRequestBytes))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client := iamv1connect.NewIamWorkloadIdentityServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, srv.URL, connecthttp.WithReadMaxBytes(0))))

	// Act
	_, err = client.ExchangeWorkloadIdentityToken(context.Background(),
		&iamv1.ExchangeWorkloadIdentityTokenRequest{ProjectedToken: signed})

	// Assert
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("code = %v, want Unauthenticated (err=%v)", connect.CodeOf(err), err)
	}
	if hydraCalled {
		t.Error("Hydra was called for a token with the wrong audience")
	}
	if err != nil && strings.Contains(err.Error(), "audience") {
		t.Errorf("error %q leaks the refusal reason", err)
	}
}

// TestNewWorkloadIdentityHandler_RejectsOversizedBody guards the unauthenticated
// route against buffering an arbitrarily large projected_token.
func TestNewWorkloadIdentityHandler_RejectsOversizedBody(t *testing.T) {
	cfg := config{HydraPublicURL: "http://unused", WorkloadIdentity: workloadIdentityConfig{
		ProjectPlatformAddr: "unused", Audience: "a", ClientID: "c", ClientSecret: "s",
	}}
	server := newWorkloadIdentityServer(cfg, fakeBindingRepo{}, http.DefaultClient, registryOf(), nil)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server, connecthttp.WithReadMaxBytes(workloadIdentityMaxRequestBytes))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client := iamv1connect.NewIamWorkloadIdentityServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, srv.URL, connecthttp.WithReadMaxBytes(0))))

	_, err := client.ExchangeWorkloadIdentityToken(context.Background(),
		&iamv1.ExchangeWorkloadIdentityTokenRequest{ProjectedToken: strings.Repeat("a", 1<<20)})

	if connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("code = %v, want ResourceExhausted (err=%v)", connect.CodeOf(err), err)
	}
}

func TestStartWorkloadIdentityTrustSync_IsOffWhenWorkloadIdentityIsDisabled(t *testing.T) {
	started := startWorkloadIdentityTrustSync(context.Background(), config{}, fakeBindingRepo{}, http.DefaultClient, nil)

	if started {
		t.Fatal("started = true, want false when workload identity is not configured")
	}
}

// TestStartWorkloadIdentityTrustSync_RegistersTrustForCurrentIssuerKeys proves
// the wired job reads the API server's JWKS and the bindings and registers a
// Hydra grant for the bound subject without waiting for a binding RPC.
func TestStartWorkloadIdentityTrustSync_RegistersTrustForCurrentIssuerKeys(t *testing.T) {
	// Arrange
	jwksServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"keys":[{"kty":"RSA","kid":"k1","use":"sig","alg":"RS256","n":"AQAB","e":"AQAB"}]}`))
	}))
	defer jwksServer.Close()
	granted := make(chan map[string]any, 1)
	hydra := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			_, _ = w.Write([]byte(`[]`))
		case http.MethodPost:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			select {
			case granted <- body:
			default:
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"grant-1"}`))
		}
	}))
	defer hydra.Close()
	issuer := "https://kubernetes.default.svc"
	cfg := config{
		HydraAdminURL: hydra.URL,
		WorkloadIdentity: workloadIdentityConfig{
			ProjectPlatformAddr: "unused", Audience: "minerva-workload",
			TrustSyncInterval: time.Hour,
		},
	}
	bindings := fakeBindingRepo{binding: repo.WorkloadIdentityBinding{Issuer: issuer, Subject: "system:serviceaccount:env-e1:app-a"}}
	ctx := t.Context()

	// Act
	started := startWorkloadIdentityTrustSync(ctx, cfg, bindings, &http.Client{Timeout: 5 * time.Second},
		registryOf(workloadidentity.ClusterIssuer{ClusterID: "default", Issuer: issuer, JWKSURL: jwksServer.URL}))

	// Assert
	if !started {
		t.Fatal("started = false, want true")
	}
	select {
	case body := <-granted:
		if body["issuer"] != issuer || body["subject"] != "system:serviceaccount:env-e1:app-a" {
			t.Errorf("grant = %v, want issuer %q and the bound subject", body, issuer)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no Hydra grant registered within 5s of start")
	}
}

func TestNewBindingRevoker_IsNilWhenWorkloadIdentityIsDisabled(t *testing.T) {
	if got := newBindingRevoker(config{}, fakeBindingRepo{}, http.DefaultClient, nil); got != nil {
		t.Fatalf("got %v, want nil so ServiceAccount deletion skips binding revocation", got)
	}
}

func TestNewBindingRevoker_IsSetWhenWorkloadIdentityIsConfigured(t *testing.T) {
	cfg := config{
		HydraAdminURL:    "http://hydra:4445",
		WorkloadIdentity: workloadIdentityConfig{ProjectPlatformAddr: "127.0.0.1:2", Audience: "minerva-workload"},
	}

	if got := newBindingRevoker(cfg, fakeBindingRepo{}, http.DefaultClient, registryOf()); got == nil {
		t.Fatal("got nil, want a BindingService so deleting a ServiceAccount revokes its Hydra grants")
	}
}

func TestNewProjectAgentOption_IsOffUnlessWorkloadIdentityAndPullAudienceAreSet(t *testing.T) {
	cases := map[string]config{
		"workload identity off": {WorkloadIdentity: workloadIdentityConfig{PullAudience: "minerva-registry-pull"}},
		"no pull audience":      {WorkloadIdentity: workloadIdentityConfig{ProjectPlatformAddr: "project-admin:8098"}},
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			opt, err := newProjectAgentOption(context.Background(), cfg, registryOf())

			// Assert
			if err != nil || opt != nil {
				t.Fatalf("newProjectAgentOption = (%v, %v), want (nil, nil)", opt != nil, err)
			}
		})
	}
}

// A workload cluster's JWKS is served by its kube-apiserver, certified by that cluster's own CA.
func TestClusterJWKSClientAddsTheClusterCAsToTheTrustRoots(t *testing.T) {
	// Arrange
	apiserver, caFile := platformtlstest.Server(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

	// Act
	plain, plainErr := clusterJWKSClient("")
	trusting, trustingErr := clusterJWKSClient(caFile)

	// Assert
	if plainErr != nil || trustingErr != nil {
		t.Fatalf("clusterJWKSClient: %v / %v", plainErr, trustingErr)
	}
	if _, err := plain.Client().Get(apiserver.URL); err == nil {
		t.Fatal("the apiserver was trusted without its CA")
	}
	resp, err := trusting.Client().Get(apiserver.URL)
	if err != nil {
		t.Fatalf("Get with the cluster CA: %v", err)
	}
	_ = resp.Body.Close()
	if trusting.Client().Timeout != workloadIdentityHTTPTimeout {
		t.Errorf("timeout = %v, want %v", trusting.Client().Timeout, workloadIdentityHTTPTimeout)
	}
}

func TestClusterJWKSClientRefusesAnUnreadableBundle(t *testing.T) {
	if _, err := clusterJWKSClient("/nonexistent/ca.crt"); err == nil {
		t.Fatal("want an error: iam-admin must not start trusting less than configured")
	}
}
