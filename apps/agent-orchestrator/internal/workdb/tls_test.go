package workdb

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// A URL without sslmode would let the driver fall back to a connection without encryption.
func TestOpenWithACAOnlyConnectsEncrypted(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, err)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "ca"}, NotAfter: time.Now().Add(time.Hour), IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	must(t, err)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))

	for _, url := range []string{"postgres://u:p@db.example/app", "postgres://u:p@db.example/app?sslmode=disable"} {
		s, err := Open(ctx, url, ca, roomy, work.Concurrency{})
		must(t, err)
		config := s.pool.Config().ConnConfig
		s.Close()
		if config.TLSConfig == nil || config.TLSConfig.ServerName != "db.example" || config.TLSConfig.InsecureSkipVerify || config.TLSConfig.RootCAs == nil {
			t.Errorf("%s: TLS = %+v", url, config.TLSConfig)
		}
		if len(config.Fallbacks) != 0 {
			t.Errorf("%s: %d fallbacks", url, len(config.Fallbacks))
		}
	}
	// The server of the tests has no TLS: it must not be used then.
	s, err := Open(ctx, server, ca, roomy, work.Concurrency{})
	must(t, err)
	defer s.Close()
	if err := s.pool.Ping(ctx); err == nil {
		t.Error("connected without encryption")
	}
}
