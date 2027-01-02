package e2e

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
	"github.com/lon9/minerva/services/iam/workloadidentity"
)

const (
	e2eWorkloadIssuer   = "https://kubernetes.default.svc.cluster.local"
	e2eWorkloadClientID = "workload-identity-exchanger"
	e2eWorkloadSecret   = "workload-identity-exchanger-secret"
	e2eWorkloadKID      = "e2e-k8s-key"
)

// staticIssuerJWK serves the public half of the test's stand-in for the K8s
// API server's signing key, in the shape HydraTrust registers.
type staticIssuerJWK struct{ raw json.RawMessage }

func (s staticIssuerJWK) IssuerJWKs(context.Context, string) ([]json.RawMessage, error) {
	return []json.RawMessage{s.raw}, nil
}

// onlyIssuer resolves every cluster to one issuer: the e2e tests bind a single
// stand-in cluster per BindingService.
type onlyIssuer string

func (o onlyIssuer) IssuerForCluster(context.Context, string) (string, error) { return string(o), nil }

// e2eCluster is the cluster ID the e2e bindings are created for.
const e2eCluster = "default"

// k8sKeys reads one cluster's own JWKS, ignoring the issuer argument.
type k8sKeys struct{ jwks *workloadidentity.K8sJWKS }

func (k k8sKeys) IssuerJWKs(ctx context.Context, _ string) ([]json.RawMessage, error) {
	return k.jwks.IssuerJWKs(ctx)
}

// rotatingIssuerJWKs is a mutable key set, standing in for an API server whose
// signing keys are rotated.
type rotatingIssuerJWKs struct {
	mu   sync.Mutex
	keys []json.RawMessage
}

func (r *rotatingIssuerJWKs) IssuerJWKs(context.Context, string) ([]json.RawMessage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]json.RawMessage(nil), r.keys...), nil
}

func (r *rotatingIssuerJWKs) set(keys ...json.RawMessage) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keys = keys
}

func rsaPublicJWK(t *testing.T, key *rsa.PublicKey) json.RawMessage {
	t.Helper()
	return rsaPublicJWKWithKID(t, key, e2eWorkloadKID)
}

func rsaPublicJWKWithKID(t *testing.T, key *rsa.PublicKey, kid string) json.RawMessage {
	t.Helper()
	enc := func(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
	raw, err := json.Marshal(map[string]string{
		"kty": "RSA", "alg": "RS256", "use": "sig", "kid": kid,
		"n": enc(key.N.Bytes()), "e": enc(big.NewInt(int64(key.E)).Bytes()),
	})
	if err != nil {
		t.Fatalf("marshal jwk: %v", err)
	}
	return raw
}

func registerJWTBearerClient(t *testing.T, hydraAdminBaseURL string) {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"client_id":                  e2eWorkloadClientID,
		"client_secret":              e2eWorkloadSecret,
		"grant_types":                []string{"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"scope":                      "workload_identity",
		"audience":                   []string{e2eAudience},
		"token_endpoint_auth_method": "client_secret_basic",
	})
	if err != nil {
		t.Fatalf("marshal client: %v", err)
	}
	resp, err := http.Post(hydraAdminBaseURL+"/admin/clients", "application/json", jsonBody(body))
	if err != nil {
		t.Fatalf("register jwt-bearer client: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register jwt-bearer client: status %d", resp.StatusCode)
	}
}

// TestJWTBearerGrant_RealHydraResolvesTheBoundServiceAccount checks, against a
// real Hydra, the two assumptions the Workload Identity design leaves unverified
// (docs/todo/application-execution-implementation-todo.md): the token hook's
// session.subject carries the presented assertion's sub, and Hydra accepts the
// trust registered by HydraTrust. A K8s-shaped assertion (iss/sub/aud/iat/exp/jti)
// from a bound subject must yield a token for the bound ServiceAccount; an
// unbound subject must be refused.
func TestJWTBearerGrant_RealHydraResolvesTheBoundServiceAccount(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	serviceAccounts := repo.NewServiceAccountRepository(pool)
	bindings := repo.NewWorkloadIdentityBindingRepository(pool)

	port := freePort(t)
	iamAdminBaseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	hydra := startHydra(t, ctx, hydraTokenHookURL(port), iamAdminBaseURL, "")
	registerJWTBearerClient(t, hydra.AdminBaseURL)

	mux := http.NewServeMux()
	mux.Handle("POST /iam/token-hook", &hydralogin.TokenHookHandler{
		Accounts: serviceAccounts, Operators: repo.NewPlatformOperatorRepository(pool),
		TrustedServices: repo.NewTrustedSystemServiceRepository(pool), WorkloadBindings: bindings,
	})
	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(lis)
	t.Cleanup(func() { srv.Close() })

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	const subject = "system:serviceaccount:env-e2e:app-e2e"
	saID, err := serviceAccounts.Create(ctx, uuid.New().String(), "workload-e2e")
	if err != nil {
		t.Fatalf("create service account: %v", err)
	}
	trust := workloadidentity.NewHydraTrust(http.DefaultClient, hydra.AdminBaseURL, staticIssuerJWK{rsaPublicJWK(t, &key.PublicKey)})
	store := workloadidentity.NewPostgresStore(bindings)
	svc := workloadidentity.NewBindingService(store, trust, onlyIssuer(e2eWorkloadIssuer), e2eAudience)
	if _, err := svc.Create(ctx, saID, subject, e2eCluster); err != nil {
		t.Fatalf("create binding: %v", err)
	}

	tokenURL := hydra.PublicBaseURL + "/oauth2/token"
	signAssertion := func(sub, kid string, signKey *rsa.PrivateKey) string {
		now := time.Now()
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"iss": e2eWorkloadIssuer, "sub": sub, "aud": tokenURL,
			"iat": now.Unix(), "exp": now.Add(10 * time.Minute).Unix(), "jti": uuid.New().String(),
		})
		tok.Header["kid"] = kid
		signed, err := tok.SignedString(signKey)
		if err != nil {
			t.Fatalf("sign assertion: %v", err)
		}
		return signed
	}
	assertion := func(sub string) string { return signAssertion(sub, e2eWorkloadKID, key) }
	exchanger := workloadidentity.NewHydraExchanger(http.DefaultClient, hydra.PublicBaseURL, e2eWorkloadClientID, e2eWorkloadSecret, e2eAudience)

	t.Run("bound subject gets a token for the bound service account", func(t *testing.T) {
		got, err := exchanger.Exchange(ctx, assertion(subject), "")
		if err != nil {
			t.Fatalf("Exchange: %v", err)
		}
		if accessTokenClaim(t, got.Value, "client_id") != e2eWorkloadClientID {
			t.Errorf("client_id = %v", accessTokenClaim(t, got.Value, "client_id"))
		}
		ext := accessTokenExt(t, got.Value)
		if ext["principal_type"] != "service_account" || ext["principal_id"] != saID {
			t.Errorf("ext = %v, want principal_type=service_account principal_id=%s", ext, saID)
		}
	})

	t.Run("unbound subject is refused", func(t *testing.T) {
		_, err := exchanger.Exchange(ctx, assertion("system:serviceaccount:env-e2e:someone-else"), "")
		if err == nil || !strings.Contains(err.Error(), "unexpected status") {
			t.Errorf("Exchange err = %v, want a refusal from Hydra", err)
		}
	})

	// The binding row would vanish with the ServiceAccount through its foreign
	// key, but only the revocation removes Hydra's JWT Bearer grant for the
	// subject, so Hydra has to be asked about the grant itself.
	t.Run("deleting the service account revokes the hydra grant of its bindings", func(t *testing.T) {
		const doomedSubject = "system:serviceaccount:env-e2e:doomed"
		doomedID, err := serviceAccounts.Create(ctx, uuid.New().String(), "workload-doomed")
		if err != nil {
			t.Fatalf("create service account: %v", err)
		}
		binding, err := svc.Create(ctx, doomedID, doomedSubject, e2eCluster)
		if err != nil {
			t.Fatalf("create binding: %v", err)
		}
		grantURL := hydra.AdminBaseURL + "/admin/trust/grants/jwt-bearer/issuers/" + binding.HydraGrantID
		grantStatus := func() int {
			resp, err := http.Get(grantURL)
			if err != nil {
				t.Fatalf("get hydra grant: %v", err)
			}
			defer resp.Body.Close()
			return resp.StatusCode
		}
		if got := grantStatus(); got != http.StatusOK {
			t.Fatalf("grant status before delete = %d, want 200", got)
		}

		accountService := admin.NewServiceAccountService(serviceAccounts, nil, admin.WithBindingRevoker(svc))
		if err := accountService.Delete(ctx, doomedID); err != nil {
			t.Fatalf("Delete service account: %v", err)
		}

		if got := grantStatus(); got != http.StatusNotFound {
			t.Errorf("grant status after delete = %d, want 404", got)
		}
		if _, err := exchanger.Exchange(ctx, assertion(doomedSubject), ""); err == nil {
			t.Error("a deleted service account's subject still exchanges for a token")
		}
	})

	// The same ServiceAccount name exists in every workload cluster (ADR-0097),
	// so the token hook must tell clusters apart by the assertion's issuer.
	t.Run("same subject under two issuers resolves per issuer", func(t *testing.T) {
		const dupSubject = "system:serviceaccount:orchestrator:orchestrator"
		const issuerB = "https://oidc.cluster-b.example"
		keyB := mustRSAKey(t)
		saA, err := serviceAccounts.Create(ctx, uuid.New().String(), "orchestrator-cluster-a")
		if err != nil {
			t.Fatalf("create service account A: %v", err)
		}
		saB, err := serviceAccounts.Create(ctx, uuid.New().String(), "orchestrator-cluster-b")
		if err != nil {
			t.Fatalf("create service account B: %v", err)
		}
		svcA := workloadidentity.NewBindingService(store, workloadidentity.NewHydraTrust(http.DefaultClient, hydra.AdminBaseURL, staticIssuerJWK{rsaPublicJWKWithKID(t, &key.PublicKey, "dup-a")}), onlyIssuer(e2eWorkloadIssuer), e2eAudience)
		svcB := workloadidentity.NewBindingService(store, workloadidentity.NewHydraTrust(http.DefaultClient, hydra.AdminBaseURL, staticIssuerJWK{rsaPublicJWKWithKID(t, &keyB.PublicKey, "dup-b")}), onlyIssuer(issuerB), e2eAudience)
		if _, err := svcA.Create(ctx, saA, dupSubject, e2eCluster); err != nil {
			t.Fatalf("create binding A: %v", err)
		}
		if _, err := svcB.Create(ctx, saB, dupSubject, e2eCluster); err != nil {
			t.Fatalf("create binding B: %v", err)
		}
		sign := func(iss, kid string, k *rsa.PrivateKey) string {
			now := time.Now()
			tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
				"iss": iss, "sub": dupSubject, "aud": tokenURL,
				"iat": now.Unix(), "exp": now.Add(10 * time.Minute).Unix(), "jti": uuid.New().String(),
			})
			tok.Header["kid"] = kid
			signed, err := tok.SignedString(k)
			if err != nil {
				t.Fatalf("sign assertion: %v", err)
			}
			return signed
		}
		for _, c := range []struct {
			iss, kid string
			key      *rsa.PrivateKey
			wantSA   string
		}{
			{e2eWorkloadIssuer, "dup-a", key, saA},
			{issuerB, "dup-b", keyB, saB},
		} {
			got, err := exchanger.Exchange(ctx, sign(c.iss, c.kid, c.key), "")
			if err != nil {
				t.Fatalf("Exchange(%s): %v", c.iss, err)
			}
			if id := accessTokenExt(t, got.Value)["principal_id"]; id != c.wantSA {
				t.Errorf("issuer %s: principal_id = %v, want %s", c.iss, id, c.wantSA)
			}
		}
	})

	// Hydra holds one key per grant, so a rotation must be followed by the
	// synchronizer: the new key is trusted and the retired key stops working.
	t.Run("trust sync follows an issuer key rotation", func(t *testing.T) {
		const rotSubject = "system:serviceaccount:env-e2e:app-rotating"
		rotSA, err := serviceAccounts.Create(ctx, uuid.New().String(), "workload-rotating")
		if err != nil {
			t.Fatalf("create service account: %v", err)
		}
		oldKey, newKey := key, mustRSAKey(t)
		source := &rotatingIssuerJWKs{}
		source.set(rsaPublicJWKWithKID(t, &oldKey.PublicKey, "rot-old"))
		rotTrust := workloadidentity.NewHydraTrust(http.DefaultClient, hydra.AdminBaseURL, source)
		rotSvc := workloadidentity.NewBindingService(store, rotTrust, onlyIssuer(e2eWorkloadIssuer), e2eAudience)
		if _, err := rotSvc.Create(ctx, rotSA, rotSubject, e2eCluster); err != nil {
			t.Fatalf("create binding: %v", err)
		}
		syncer := workloadidentity.NewTrustSynchronizer(store, rotTrust, source, e2eWorkloadIssuer)
		exchangeWith := func(kid string, k *rsa.PrivateKey) error {
			_, err := exchanger.Exchange(ctx, signAssertion(rotSubject, kid, k), "")
			return err
		}
		if err := exchangeWith("rot-old", oldKey); err != nil {
			t.Fatalf("exchange before rotation: %v", err)
		}

		// The API server starts signing with a new key; both are published.
		source.set(rsaPublicJWKWithKID(t, &oldKey.PublicKey, "rot-old"), rsaPublicJWKWithKID(t, &newKey.PublicKey, "rot-new"))
		if err := exchangeWith("rot-new", newKey); err == nil {
			t.Fatal("new key accepted before sync, want refusal")
		}
		if err := syncer.Sync(ctx); err != nil {
			t.Fatalf("Sync: %v", err)
		}
		if err := exchangeWith("rot-new", newKey); err != nil {
			t.Fatalf("exchange with new key after sync: %v", err)
		}
		if err := exchangeWith("rot-old", oldKey); err != nil {
			t.Fatalf("old key still published, want accepted: %v", err)
		}

		// The old key leaves the JWKS.
		source.set(rsaPublicJWKWithKID(t, &newKey.PublicKey, "rot-new"))
		if err := syncer.Sync(ctx); err != nil {
			t.Fatalf("Sync after retirement: %v", err)
		}
		if err := exchangeWith("rot-old", oldKey); err == nil {
			t.Error("retired key accepted after sync, want refusal")
		}
		if err := exchangeWith("rot-new", newKey); err != nil {
			t.Errorf("exchange with current key after retirement: %v", err)
		}
	})

	// Opt-in: with E2E_K8S_KUBECONFIG pointing at a real cluster, a projected
	// token issued by its API server must be accepted the same way.
	if kubeconfig := os.Getenv("E2E_K8S_KUBECONFIG"); kubeconfig != "" {
		t.Run("real kubernetes projected token", func(t *testing.T) {
			kubectl := func(args ...string) []byte {
				out, err := exec.Command("kubectl", append([]string{"--kubeconfig", kubeconfig}, args...)...).Output()
				if err != nil {
					t.Fatalf("kubectl %v: %v", args, err)
				}
				return out
			}
			var jwks struct {
				Keys []json.RawMessage `json:"keys"`
			}
			if err := json.Unmarshal(kubectl("get", "--raw", "/openid/v1/jwks"), &jwks); err != nil || len(jwks.Keys) != 1 {
				t.Fatalf("cluster jwks: %v, %d keys", err, len(jwks.Keys))
			}
			var disco struct {
				Issuer string `json:"issuer"`
			}
			if err := json.Unmarshal(kubectl("get", "--raw", "/.well-known/openid-configuration"), &disco); err != nil {
				t.Fatalf("cluster discovery: %v", err)
			}
			const ns, sa = "default", "default"
			realSubject := "system:serviceaccount:" + ns + ":" + sa
			realSA, err := serviceAccounts.Create(ctx, uuid.New().String(), "workload-real-k8s")
			if err != nil {
				t.Fatalf("create service account: %v", err)
			}
			realSvc := workloadidentity.NewBindingService(store,
				workloadidentity.NewHydraTrust(http.DefaultClient, hydra.AdminBaseURL, staticIssuerJWK{jwks.Keys[0]}),
				onlyIssuer(disco.Issuer), e2eAudience)
			if _, err := realSvc.Create(ctx, realSA, realSubject, e2eCluster); err != nil {
				t.Fatalf("create binding: %v", err)
			}
			projected := strings.TrimSpace(string(kubectl("-n", ns, "create", "token", sa, "--audience", tokenURL, "--duration", "10m")))

			got, err := exchanger.Exchange(ctx, projected, "")
			if err != nil {
				t.Fatalf("Exchange with a real projected token: %v", err)
			}
			if ext := accessTokenExt(t, got.Value); ext["principal_id"] != realSA {
				t.Errorf("ext = %v, want principal_id=%s", ext, realSA)
			}
		})
	}
}

func mustRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return k
}

// TestHydraTrust_RealHydraAcceptsConcurrentFirstGrantsOfAKey registers the first grants of a new
// issuer key at the same time, as the first bindings of a workload cluster may be. Hydra adds the
// key with the first grant and answers 409 to the requests that lost that race.
func TestHydraTrust_RealHydraAcceptsConcurrentFirstGrantsOfAKey(t *testing.T) {
	ctx := context.Background()
	hydra := startHydra(t, ctx, hydraTokenHookURL(freePort(t)), "http://127.0.0.1:1", "")
	trust := workloadidentity.NewHydraTrust(http.DefaultClient, hydra.AdminBaseURL, nil)

	// Several keys, because one round could serialise by chance.
	const rounds, subjects = 5, 4
	for round := range rounds {
		key := rsaPublicJWKWithKID(t, &mustRSAKey(t).PublicKey, fmt.Sprintf("concurrent-%d", round))
		errs := make([]error, subjects)
		var wg sync.WaitGroup
		for i := range subjects {
			wg.Go(func() {
				_, errs[i] = trust.TrustKey(ctx, e2eWorkloadIssuer, fmt.Sprintf("system:serviceaccount:env-%d:app-%d", round, i), key)
			})
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Errorf("round %d subject %d: %v", round, i, err)
			}
		}
	}

	grants, err := trust.ListGrants(ctx, e2eWorkloadIssuer)
	if err != nil {
		t.Fatalf("list grants: %v", err)
	}
	if len(grants) != rounds*subjects {
		t.Errorf("grants = %d, want %d", len(grants), rounds*subjects)
	}
}
