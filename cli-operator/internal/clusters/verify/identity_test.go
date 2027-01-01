package verify_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/clustervalues"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

const (
	probeToken = "probe-token-that-must-not-be-printed"
	probeUser  = "platform:system:serviceaccount:default:default"
	w2URL      = "https://api-w2.example.com:6443"
	w3URL      = "https://api-w3.example.com:6443"
)

var refused = apierrors.NewUnauthorized("invalid bearer token")

func testCA(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true,
		NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// valuesDirWith records the Platform and the connection of each cluster.
func valuesDirWith(t *testing.T, ca string, clusters map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	runs := true
	none := clusterconfig.PublicAddresses{None: true}
	if err := clustervalues.WritePlatformConnection(dir, clustervalues.PlatformConnection{
		Domain: "example.com", PublicAddresses: none, DefaultRunsWorkloads: &runs}); err != nil {
		t.Fatal(err)
	}
	for id, url := range clusters {
		if err := clustervalues.WriteConnection(dir, id, clustervalues.Connection{APIServerURL: url, CAData: ca,
			PublicAddresses: none, TenantDomain: "example.com",
			Distribution: clusterconfig.DistributionExisting}); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// identity is an installation of "default", w2 and the new w3, where only w3
// accepts w3's tokens; each test breaks one thing.
type identity struct {
	t         *testing.T
	valuesDir string
	ca        string
	// What each apiserver says to the probe token.
	newUser     string
	newErr      error
	platformErr error
	otherErr    map[string]error
	tokenErr    error

	audience, account string
	presented         []string
}

func newIdentity(t *testing.T) *identity {
	ca := testCA(t)
	return &identity{t: t, ca: ca,
		valuesDir: valuesDirWith(t, ca, map[string]string{"w2": w2URL, "w3": w3URL}),
		newUser:   probeUser, platformErr: refused, otherErr: map[string]error{w2URL: refused}}
}

func (i *identity) run() verify.Result {
	registered := []*projectv1.ClusterInfo{
		{ClusterId: "default", Arch: "amd64"},
		{ClusterId: "w2", Arch: "amd64", ApiServerUrl: w2URL},
		{ClusterId: "w3", Arch: "amd64", ApiServerUrl: w3URL, OidcIssuer: w3Issuer},
	}
	d := deps(healthy(), registered...)
	platform := healthy().kube().(*fake.Clientset)
	platform.PrependReactor("create", "serviceaccounts", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() != "token" {
			return false, nil, nil
		}
		create := action.(k8stesting.CreateActionImpl)
		request := create.GetObject().(*authenticationv1.TokenRequest)
		i.audience = strings.Join(request.Spec.Audiences, ",")
		i.account = create.GetNamespace() + "/" + create.Name
		if i.tokenErr != nil {
			return true, nil, i.tokenErr
		}
		answer := request.DeepCopy()
		answer.Status.Token = probeToken
		return true, answer, nil
	})
	d.Platform = func() (kubernetes.Interface, error) { return platform, nil }
	target := joined()
	d.Target = func() (verify.Target, error) {
		out, err := target.target()
		out.UsernameOfToken = func(_ context.Context, token string) (string, error) {
			i.expect(token)
			return i.newUser, i.newErr
		}
		return out, err
	}
	d.PlatformUsernameOfToken = func(_ context.Context, token string) (string, error) {
		i.expect(token)
		i.presented = append(i.presented, "platform")
		return "someone", i.platformErr
	}
	d.UsernameAt = func(_ context.Context, url, ca, token string) (string, error) {
		i.expect(token)
		if ca != i.ca {
			i.t.Errorf("CA for %s is not the recorded one", url)
		}
		i.presented = append(i.presented, url)
		return "someone", i.otherErr[url]
	}
	cfg := w3Existing
	cfg.ValuesDir = i.valuesDir
	opts := quick
	opts.AudiencePrefix = "aud"
	return verify.Run(context.Background(), cfg, opts, d)
}

func (i *identity) expect(token string) {
	if token != probeToken {
		i.t.Errorf("presented %q, not the probe token", token)
	}
}

func TestRun_PassesWhenOnlyTheNewClusterAcceptsItsAudience(t *testing.T) {
	i := newIdentity(t)

	c := status(t, i.run().Checks, "identity.audience")

	if c.Status != preflight.StatusPass {
		t.Fatalf("identity.audience = %+v", c)
	}
	// The new cluster itself is not among those that must refuse; "default" is
	// the Platform.
	slices.Sort(i.presented)
	if want := []string{w2URL, "platform"}; !slices.Equal(i.presented, want) {
		t.Errorf("presented to %v, want %v", i.presented, want)
	}
	// A cluster that is compromised keeps what it receives, so the token is one
	// that has no rights in any workload cluster.
	if i.account != "default/default" || i.audience != "aud-w3" {
		t.Errorf("token of %s for %s", i.account, i.audience)
	}
}

func TestRun_FailsTheAudienceCheck(t *testing.T) {
	for name, tt := range map[string]struct {
		breakIt func(*identity)
		want    string
		// sent says whether the token may leave for other clusters.
		sent bool
	}{
		"another cluster accepts it": {func(i *identity) { i.otherErr[w2URL] = nil }, "w2 accepts", true},
		"the Platform accepts it":    {func(i *identity) { i.platformErr = nil }, "the Platform accepts", true},
		// Only 401 says that the token was refused.
		"another cluster cannot be reached": {func(i *identity) { i.otherErr[w2URL] = errors.New("i/o timeout") },
			"w2 could not be checked", true},
		"the Platform answers 403": {func(i *identity) {
			i.platformErr = apierrors.NewForbidden(authenticationv1.Resource("selfsubjectreviews"), "", errors.New("no"))
		}, "the Platform could not be checked", true},
		// Without this the refusals say nothing.
		"the new cluster refuses it": {func(i *identity) { i.newErr = refused }, "w3 must accept", false},
		"the new cluster takes it as another user": {func(i *identity) { i.newUser = "system:anonymous" },
			"system:anonymous", false},
		"no token": {func(i *identity) { i.tokenErr = errors.New("forbidden to create tokens") },
			"forbidden to create tokens", false},
		"a connection file is missing": {func(i *identity) {
			i.valuesDir = valuesDirWith(i.t, i.ca, map[string]string{"w3": w3URL})
		}, "w2", false},
		"a connection file has another address": {func(i *identity) {
			i.valuesDir = valuesDirWith(i.t, i.ca, map[string]string{"w2": "https://elsewhere.example.com", "w3": w3URL})
		}, "w2", false},
	} {
		t.Run(name, func(t *testing.T) {
			i := newIdentity(t)
			tt.breakIt(i)

			report := i.run().Checks

			c := status(t, report, "identity.audience")
			if c.Status != preflight.StatusFail || !strings.Contains(c.Detail, tt.want) {
				t.Errorf("identity.audience = %+v, want a failure with %q", c, tt.want)
			}
			if got := len(i.presented) > 0; got != tt.sent {
				t.Errorf("presented to %v", i.presented)
			}
			for _, check := range report {
				if strings.Contains(check.Detail, probeToken) {
					t.Errorf("%s prints the token", check.Name)
				}
			}
		})
	}
}

func TestRun_DoesNotSendATokenForAClusterThatIsNotTheRegisteredOne(t *testing.T) {
	c := status(t, verify.Run(context.Background(), w3Existing, quick, deps(healthy())).Checks, "identity.audience")

	if c.Status != preflight.StatusFail || !strings.Contains(c.Detail, "not checked") {
		t.Errorf("identity.audience = %+v", c)
	}
}
