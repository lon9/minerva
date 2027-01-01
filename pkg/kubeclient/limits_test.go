package kubeclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLimitsFromEnvDefaultsAreBoundedAndConservative(t *testing.T) {
	got, err := LimitsFromEnv(env(nil))
	if err != nil {
		t.Fatalf("LimitsFromEnv: %v", err)
	}
	if got != DefaultLimits() {
		t.Fatalf("got %+v, want %+v", got, DefaultLimits())
	}
	if got.Timeout <= 0 {
		t.Errorf("default timeout %v must be positive so every request is bounded", got.Timeout)
	}
}

func TestLimitsFromEnvReadsOverrides(t *testing.T) {
	got, err := LimitsFromEnv(env(map[string]string{
		QPSEnvVar: "50", BurstEnvVar: "80", TimeoutEnvVar: "7s",
	}))
	if err != nil {
		t.Fatalf("LimitsFromEnv: %v", err)
	}
	if got.QPS != 50 || got.Burst != 80 || got.Timeout != 7*time.Second {
		t.Fatalf("got %+v", got)
	}
}

func TestLimitsFromEnvRejectsBadValues(t *testing.T) {
	for name, m := range map[string]map[string]string{
		"qps not a number": {QPSEnvVar: "fast"},
		"qps zero":         {QPSEnvVar: "0"},
		"burst negative":   {BurstEnvVar: "-1"},
		"burst below qps":  {QPSEnvVar: "100", BurstEnvVar: "10"},
		"timeout zero":     {TimeoutEnvVar: "0s"},
		"timeout garbage":  {TimeoutEnvVar: "soon"},
	} {
		if _, err := LimitsFromEnv(env(m)); err == nil {
			t.Errorf("%s: succeeded, want error", name)
		}
	}
}

func TestLimitsApplySetsEveryRestConfigField(t *testing.T) {
	cfg := &rest.Config{}
	Limits{QPS: 11, Burst: 22, Timeout: 3 * time.Second}.apply(cfg)
	if cfg.QPS != 11 || cfg.Burst != 22 || cfg.Timeout != 3*time.Second {
		t.Fatalf("got qps=%v burst=%v timeout=%v", cfg.QPS, cfg.Burst, cfg.Timeout)
	}
}

func TestRegistryRESTConfigCarriesTheLimits(t *testing.T) {
	kc := writeKubeconfig(t, "https://127.0.0.1:1")
	want := Limits{QPS: 9, Burst: 19, Timeout: 4 * time.Second}
	r := NewRegistryWithLimits(map[string]string{"a": kc}, want)
	cfg, err := r.RESTConfig("a")
	if err != nil {
		t.Fatalf("RESTConfig: %v", err)
	}
	if cfg.QPS != 9 || cfg.Burst != 19 || cfg.Timeout != 4*time.Second {
		t.Fatalf("got qps=%v burst=%v timeout=%v", cfg.QPS, cfg.Burst, cfg.Timeout)
	}
}

func TestNewRegistryFromEnvRejectsBadLimits(t *testing.T) {
	if _, err := NewRegistryFromEnv(env(map[string]string{TimeoutEnvVar: "soon"})); err == nil {
		t.Fatal("succeeded with a bad timeout")
	}
}

// A blackholed apiserver accepts the connection and never answers. The call must
// come back with an error inside the configured timeout rather than hang.
func TestRegistryClientFailsWithinTimeoutAgainstBlackholeAPIServer(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(func() { close(release); srv.Close() })

	r := NewRegistryWithLimits(map[string]string{"a": writeKubeconfig(t, srv.URL)},
		Limits{QPS: 20, Burst: 30, Timeout: 300 * time.Millisecond})
	c, err := r.Client("a")
	if err != nil {
		t.Fatalf("Client: %v", err)
	}
	start := time.Now()
	err = c.Get(context.Background(), client.ObjectKey{Namespace: "n", Name: "x"}, &corev1.ConfigMap{})
	if err == nil {
		t.Fatal("Get against a blackhole succeeded")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Get took %v, want to give up near the 300ms timeout", d)
	}
}

func TestNewAppliesLimitsFromEnvToTheSingleClusterPath(t *testing.T) {
	kc := writeKubeconfig(t, "https://127.0.0.1:1")
	t.Setenv("KUBECONFIG", kc)
	t.Setenv(TimeoutEnvVar, "not-a-duration")
	if _, err := New(); err == nil {
		t.Fatal("New ignored an invalid timeout")
	}
}

func writeKubeconfig(t *testing.T, server string) string {
	t.Helper()
	body := `apiVersion: v1
kind: Config
clusters: [{name: c, cluster: {server: "` + server + `"}}]
users: [{name: u, user: {token: t}}]
contexts: [{name: x, context: {cluster: c, user: u}}]
current-context: x
`
	p := filepath.Join(t.TempDir(), "kc.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}
