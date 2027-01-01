package platformtls_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/platformtls"
)

// otherCA is a CA certificate that does not vouch for httptest's servers (they
// all share one built-in certificate).
func otherCA(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "other CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func get(c *http.Client, url string) error {
	resp, err := c.Get(url)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

func TestReloadingClientTrustsACAThatWasAddedAfterStart(t *testing.T) {
	// Arrange: the file starts with a CA that does not vouch for the server.
	srv, serverCA := privateServer(t)
	caFile := writeCA(t, otherCA(t))
	rc, err := platformtls.NewReloadingHTTPClient(caFile, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if get(rc.Client(), srv.URL) == nil {
		t.Fatal("the server was trusted before its CA was added: this test proves nothing")
	}
	bundle, err := os.ReadFile(serverCA)
	if err != nil {
		t.Fatal(err)
	}

	// Act
	if err := os.WriteFile(caFile, bundle, 0o600); err != nil {
		t.Fatal(err)
	}
	reloadErr := rc.Reload()

	// Assert
	if reloadErr != nil {
		t.Fatalf("Reload: %v", reloadErr)
	}
	if err := get(rc.Client(), srv.URL); err != nil {
		t.Fatalf("Get after the CA was added: %v", err)
	}
}

func TestReloadingClientKeepsTheTrustItHasWhenTheFileBecomesInvalid(t *testing.T) {
	// Arrange
	srv, serverCA := privateServer(t)
	rc, err := platformtls.NewReloadingHTTPClient(serverCA, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}

	// Act
	if err := os.WriteFile(serverCA, []byte("not a PEM"), 0o600); err != nil {
		t.Fatal(err)
	}
	reloadErr := rc.Reload()

	// Assert
	if reloadErr == nil {
		t.Error("Reload accepted a file with no certificate")
	}
	if err := get(rc.Client(), srv.URL); err != nil {
		t.Errorf("Get after a rejected reload: %v, want the previous trust kept", err)
	}
}

func TestReloadingClientRejectsAnInvalidFileAtStart(t *testing.T) {
	if _, err := platformtls.NewReloadingHTTPClient(writeCA(t, []byte("not a PEM")), time.Second); err == nil {
		t.Fatal("an invalid CA file started a client, want an error")
	}
}

func TestReloadingClientWithoutAFileUsesTheSystemRoots(t *testing.T) {
	rc, err := platformtls.NewReloadingHTTPClient("", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := rc.Reload(); err != nil {
		t.Errorf("Reload: %v", err)
	}
	if rc.Client().Timeout != time.Second {
		t.Errorf("timeout = %v, want 1s", rc.Client().Timeout)
	}
}

func TestReloadingClientWatchPicksUpAChangedFile(t *testing.T) {
	// Arrange
	srv, serverCA := privateServer(t)
	caFile := writeCA(t, otherCA(t))
	rc, err := platformtls.NewReloadingHTTPClient(caFile, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rc.Watch(ctx, 5*time.Millisecond, nil)
	bundle, _ := os.ReadFile(serverCA)

	// Act
	if err := os.WriteFile(caFile, bundle, 0o600); err != nil {
		t.Fatal(err)
	}

	// Assert
	deadline := time.Now().Add(2 * time.Second)
	for get(rc.Client(), srv.URL) != nil {
		if time.Now().After(deadline) {
			t.Fatal("the watch never picked up the new CA")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
