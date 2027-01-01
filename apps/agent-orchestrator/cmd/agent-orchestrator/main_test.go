package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/confine"
)

func TestMain(m *testing.M) {
	confine.Main()
	os.Exit(m.Run())
}

func testCA(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour), IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// settings is a complete configuration whose platform nobody calls.
func settings(t *testing.T, port int) func(string) string {
	t.Helper()
	values := map[string]string{
		"PORT":                   strconv.Itoa(port),
		"MINERVA_API_URL":        "127.0.0.1:1",
		"MINERVA_PROJECT_ID":     "p",
		"MINERVA_ENVIRONMENT_ID": "e",
		"VOLUME_NAME":            "repo",
		"VOLUME_DIR":             t.TempDir(),
		"WORKSPACE_IMAGE":        "image",
		"LLM_BASE_URL":           "https://llm.example.invalid/v1",
		"LLM_MODEL":              "model",
		"LLM_API_KEY":            "key",
		"GITHUB_REPOSITORY":      "owner/name",
		"GITHUB_TOKEN":           "token",
		"DATABASE_URL":           "postgres://u:p@127.0.0.1:1/app",
		"DATABASE_CA_CERT":       testCA(t),
	}
	return func(name string) string { return values[name] }
}

func tokenFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("jwt"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func TestServeRejectsABadConfiguration(t *testing.T) {
	err := serve(context.Background(), func(string) string { return "" }, tokenFile(t))

	if err == nil || !strings.Contains(err.Error(), "MINERVA_API_URL") {
		t.Errorf("err = %v", err)
	}
}

func TestServeNeedsAWorkloadIdentityToken(t *testing.T) {
	err := serve(context.Background(), settings(t, 8080), filepath.Join(t.TempDir(), "missing"))

	if err == nil || !strings.Contains(err.Error(), "connect to the platform") {
		t.Errorf("err = %v", err)
	}
}

func TestServeNeedsTheClaudeProgramForItsEngine(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	valid := settings(t, 8080)
	err := serve(context.Background(), func(name string) string {
		switch name {
		case "AGENT_ENGINE":
			return "claude"
		case "ANTHROPIC_API_KEY":
			return "key"
		}
		return valid(name)
	}, tokenFile(t))

	if err == nil || !strings.Contains(err.Error(), "AGENT_ENGINE") {
		t.Errorf("err = %v", err)
	}
}

func TestServeReportsAPortInUse(t *testing.T) {
	port := listen(t).Addr().(*net.TCPAddr).Port

	err := serve(context.Background(), settings(t, port), tokenFile(t))

	if err == nil || !strings.Contains(err.Error(), "address already in use") {
		t.Errorf("err = %v", err)
	}
}

// The database may come up later than the application.
func TestServeAnswersWithoutTheDatabase(t *testing.T) {
	free := listen(t)
	port := free.Addr().(*net.TCPAddr).Port
	if err := free.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	valid, token := settings(t, port), tokenFile(t)
	go func() { served <- serve(ctx, valid, token) }()

	for path, want := range map[string]int{"/healthz": http.StatusOK, "/status": http.StatusServiceUnavailable} {
		var response *http.Response
		var err error
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if response, err = http.Get("http://127.0.0.1:" + strconv.Itoa(port) + path); err == nil {
				break
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != want {
			t.Errorf("GET %s = %d, want %d", path, response.StatusCode, want)
		}
	}

	cancel()
	if err := <-served; err != nil {
		t.Errorf("err = %v", err)
	}
}

func TestServeStopsWhenItsContextEnds(t *testing.T) {
	free := listen(t)
	port := free.Addr().(*net.TCPAddr).Port
	if err := free.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := serve(ctx, settings(t, port), tokenFile(t)); err != nil {
		t.Errorf("err = %v", err)
	}
}

// The run's cleanup needs the grace period, so it does not wait for the open requests, and the
// process does not end before the cleanup has.
func TestServeHTTPCancelsRunsAtOnceAndWaitsForThem(t *testing.T) {
	listener := listen(t)
	entered := make(chan struct{})
	cancelled := make(chan struct{})
	cleanedUp := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-cancelled // the request ends only after the runs were cancelled
		_, _ = io.WriteString(w, "done")
	})
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() {
		served <- serveHTTP(ctx, listener, handler, func() {
			close(cancelled)
			<-cleanedUp
		})
	}()
	answered := make(chan error, 1)
	go func() {
		response, err := http.Get("http://" + listener.Addr().String())
		if err == nil {
			err = response.Body.Close()
		}
		answered <- err
	}()
	<-entered

	cancel()

	if err := <-answered; err != nil {
		t.Fatalf("request: %v", err)
	}
	select {
	case err := <-served:
		t.Fatalf("returned before the cleanup ended: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(cleanedUp)
	if err := <-served; err != nil {
		t.Errorf("err = %v", err)
	}
}

func TestServeHTTPReportsAServerThatStops(t *testing.T) {
	listener := listen(t)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	err := serveHTTP(context.Background(), listener, http.NotFoundHandler(), func() {})

	if err == nil {
		t.Error("want error")
	}
}
