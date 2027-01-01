package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
	"github.com/lon9/minerva/services/iam/workloadidentity"
)

func writePEM(t *testing.T, path, typ string, der []byte) {
	t.Helper()
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// saKeyFiles writes the signing key (PKCS#8) and the public keys the API
// server verifies with (PKIX, one file per key so the flag can repeat).
type saKeyFiles struct{ dir string }

func (f saKeyFiles) newKey(t *testing.T, name string) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	priv, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatalf("marshal private key: %v", err)
	}
	pub, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatalf("marshal public key: %v", err)
	}
	writePEM(t, filepath.Join(f.dir, name+".key"), "PRIVATE KEY", priv)
	writePEM(t, filepath.Join(f.dir, name+".pub"), "PUBLIC KEY", pub)
	return k
}

func (f saKeyFiles) path(name, ext string) string { return filepath.Join(f.dir, name+ext) }

// TestK8sAPIServerKeyRotation_RealAPIServerRealHydra drives the trust
// synchronizer against a real kube-apiserver whose service account signing key
// is rotated (ADR-0067 addendum): its own /openid/v1/jwks is the key source and
// its TokenRequest API mints the projected tokens. Needs KUBEBUILDER_ASSETS.
func TestK8sAPIServerKeyRotation_RealAPIServerRealHydra(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set; fetch with setup-envtest")
	}
	ctx := context.Background()
	keys := saKeyFiles{dir: t.TempDir()}
	keys.newKey(t, "a")
	keys.newKey(t, "b")

	env := &envtest.Environment{}
	apiServer := env.ControlPlane.GetAPIServer()
	var apiLog bytes.Buffer
	apiServer.Err = &apiLog
	configureSA := func(signer string, verifiers ...string) {
		args := apiServer.Configure()
		args.Set("service-account-signing-key-file", keys.path(signer, ".key"))
		args.Set("service-account-issuer", "https://kubernetes.default.svc.cluster.local")
		args.Set("service-account-jwks-uri", "https://kubernetes.default.svc.cluster.local/openid/v1/jwks")
		args.Set("service-account-key-file")
		for _, v := range verifiers {
			args.Append("service-account-key-file", keys.path(v, ".pub"))
		}
	}
	configureSA("a", "a")
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("start kube-apiserver: %v", err)
	}
	t.Cleanup(func() { _ = env.Stop() })

	// envtest re-issues its CA and client certificate when the API server is
	// restarted, so credentials are swapped in after each restart.
	swap := &swapTransport{}
	k8sHTTP := &http.Client{Transport: swap, Timeout: 10 * time.Second}
	var clientset kubernetes.Interface
	useCredentials := func(c *rest.Config) {
		t.Helper()
		rt, err := rest.TransportFor(c)
		if err != nil {
			t.Fatalf("transport: %v", err)
		}
		swap.set(rt)
		if clientset, err = kubernetes.NewForConfig(c); err != nil {
			t.Fatalf("clientset: %v", err)
		}
	}
	useCredentials(cfg)
	const ns, saName = "default", "app"
	if _, err := clientset.CoreV1().ServiceAccounts(ns).Create(ctx, &corev1.ServiceAccount{Name: saName}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create k8s service account: %v", err)
	}

	pool := dbtest.NewPostgres(t)
	serviceAccounts := repo.NewServiceAccountRepository(pool)
	bindings := repo.NewWorkloadIdentityBindingRepository(pool)
	port := freePort(t)
	hydra := startHydra(t, ctx, hydraTokenHookURL(port), fmt.Sprintf("http://127.0.0.1:%d", port), "")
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

	jwksURL := strings.TrimRight(cfg.Host, "/") + "/openid/v1/jwks"
	issuer := "https://kubernetes.default.svc.cluster.local"
	source := workloadidentity.NewK8sJWKS(k8sHTTP, jwksURL)
	trust := workloadidentity.NewHydraTrust(http.DefaultClient, hydra.AdminBaseURL, k8sKeys{source})
	store := workloadidentity.NewPostgresStore(bindings)
	saID, err := serviceAccounts.Create(ctx, uuid.New().String(), "workload-k8s-rotation")
	if err != nil {
		t.Fatalf("create service account: %v", err)
	}
	subject := "system:serviceaccount:" + ns + ":" + saName
	if _, err := workloadidentity.NewBindingService(store, trust, onlyIssuer(issuer), e2eAudience).Create(ctx, saID, subject, e2eCluster); err != nil {
		t.Fatalf("create binding: %v", err)
	}
	syncer := workloadidentity.NewTrustSynchronizer(store, trust, k8sKeys{source}, issuer)
	exchanger := workloadidentity.NewHydraExchanger(http.DefaultClient, hydra.PublicBaseURL, e2eWorkloadClientID, e2eWorkloadSecret, e2eAudience)
	tokenURL := hydra.PublicBaseURL + "/oauth2/token"

	mint := func() string {
		t.Helper()
		exp := int64(600)
		resp, err := clientset.CoreV1().ServiceAccounts(ns).CreateToken(ctx, saName, &authenticationv1.TokenRequest{
			Spec: authenticationv1.TokenRequestSpec{Audiences: []string{tokenURL}, ExpirationSeconds: &exp},
		}, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("TokenRequest: %v", err)
		}
		return resp.Status.Token
	}
	jwksKIDs := func() []string {
		t.Helper()
		set, err := source.IssuerJWKs(ctx)
		if err != nil {
			t.Fatalf("jwks: %v", err)
		}
		var kids []string
		for _, k := range set {
			var v struct {
				Kid string `json:"kid"`
			}
			_ = json.Unmarshal(k, &v)
			kids = append(kids, v.Kid)
		}
		return kids
	}
	restart := func(signer string, verifiers ...string) {
		t.Helper()
		if err := apiServer.Stop(); err != nil {
			t.Fatalf("stop kube-apiserver: %v", err)
		}
		configureSA(signer, verifiers...)
		if err := apiServer.Start(); err != nil {
			t.Fatalf("restart kube-apiserver: %v", err)
		}
		user, err := env.ControlPlane.AddUser(envtest.User{Name: "rotation-test", Groups: []string{"system:masters"}}, nil)
		if err != nil {
			t.Fatalf("add user after restart: %v", err)
		}
		useCredentials(user.Config())
		deadline := time.Now().Add(60 * time.Second)
		for {
			_, err := source.IssuerJWKs(ctx)
			if err == nil {
				return
			}
			if time.Now().After(deadline) {
				tail := apiLog.String()
				if len(tail) > 3000 {
					tail = tail[len(tail)-3000:]
				}
				t.Fatalf("kube-apiserver did not come back: %v\n%s", err, tail)
			}
			time.Sleep(time.Second)
		}
	}
	exchange := func(token string) error { _, err := exchanger.Exchange(ctx, token, ""); return err }

	if err := syncer.Sync(ctx); err != nil {
		t.Fatalf("initial Sync: %v", err)
	}
	// Hydra refuses a replayed assertion (jti), so every exchange needs its own
	// token. The ones signed by A are minted now, before the API server stops
	// signing with it.
	tokenA, tokenAWhilePublished, tokenAAfterRetirement := mint(), mint(), mint()
	if err := exchange(tokenA); err != nil {
		t.Fatalf("exchange token signed by key A: %v", err)
	}
	kidsA := jwksKIDs()

	// Rotation: the API server signs with B and publishes A and B.
	restart("b", "b", "a")
	if got := jwksKIDs(); len(got) != 2 {
		t.Fatalf("jwks after rotation has kids %v, want A and B", got)
	}
	tokenB := mint()
	if err := exchange(tokenB); err == nil {
		t.Fatal("token signed by new key B accepted before sync, want refusal")
	}
	if err := syncer.Sync(ctx); err != nil {
		t.Fatalf("Sync after rotation: %v", err)
	}
	if err := exchange(tokenB); err != nil {
		t.Fatalf("token signed by key B after sync: %v", err)
	}
	if err := exchange(tokenAWhilePublished); err != nil {
		t.Fatalf("token signed by key A while still published: %v", err)
	}

	// Retirement: A leaves the JWKS.
	restart("b", "b")
	if got := jwksKIDs(); len(got) != 1 || got[0] == kidsA[0] {
		t.Fatalf("jwks after retirement has kids %v, want only B", got)
	}
	if err := syncer.Sync(ctx); err != nil {
		t.Fatalf("Sync after retirement: %v", err)
	}
	if err := exchange(tokenAAfterRetirement); err == nil {
		t.Error("token signed by retired key A accepted after sync, want refusal")
	}
	if err := exchange(mint()); err != nil {
		t.Errorf("token signed by key B after retirement: %v", err)
	}
}

// swapTransport delegates to a replaceable RoundTripper.
type swapTransport struct {
	mu sync.RWMutex
	rt http.RoundTripper
}

func (s *swapTransport) set(rt http.RoundTripper) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rt = rt
}

func (s *swapTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.RLock()
	rt := s.rt
	s.mu.RUnlock()
	return rt.RoundTrip(r)
}
