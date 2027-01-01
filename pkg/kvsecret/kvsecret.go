// Package kvsecret builds the two Secrets of a KVStore (ADR-0154): the connection Secret that
// tenants read (password, URI, CA) and the server Secret the Valkey Pod mounts (ACL file,
// certificate, key, CA). kv-admin writes them, as database-admin handles a Database's credentials;
// the Orchestrator never reads or writes them, it only names them in the Pod's volumes.
package kvsecret

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"maps"
	"math/big"
	"strconv"
	"time"
)

const (
	// UserName is the one ACL user tenants connect as; the default user is off.
	UserName = "app"
	// Port is the TLS port the Service and the Pod listen on.
	Port = 6379

	// passwordBytes is the entropy of the generated password (hex encoded, so 2x as long).
	passwordBytes = 24
	// certValidity is how long the per-store CA and server certificate last. Rotating
	// certificates is not designed yet (spike C2); until it is, a long validity keeps stores
	// from expiring under their tenants.
	certValidity = 10 * 365 * 24 * time.Hour
)

// Secret data keys. Tenants read the connection keys through kv_ref; the Pod mounts the server keys.
const (
	KeyPassword = "password"
	KeyHost     = "host"
	KeyPort     = "port"
	KeyURI      = "uri"
	KeyCA       = "ca.crt"
	KeyACL      = "users.acl"
	KeyCert     = "tls.crt"
	KeyPrivate  = "tls.key"
)

// Store identifies a KVStore: its generated id (the CRD name), the DNS-1035 name that is also
// its Service name, and the Environment Namespace.
type Store struct {
	ID, Name, Namespace string
}

// ConnSecretName is the Secret tenants read.
func ConnSecretName(kvID string) string { return kvID + "-conn" }

// ServerSecretName is the Secret the Pod mounts; nothing else reads it.
func ServerSecretName(kvID string) string { return kvID + "-server" }

// Host is the in-cluster name of the Service.
func (s Store) Host() string { return s.Name + "." + s.Namespace + ".svc" }

// URI is the rediss:// connection string; with an empty password it carries none.
func (s Store) URI(password string) string {
	userinfo := UserName
	if password != "" {
		userinfo += ":" + password
	}
	return "rediss://" + userinfo + "@" + s.Host() + ":" + strconv.Itoa(Port)
}

// Material is the content of both Secrets.
type Material struct {
	Conn, Server map[string][]byte
}

// NewPassword returns a fresh random password.
func NewPassword() (string, error) {
	b := make([]byte, passwordBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate password: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// ACLFile is the aclfile the Pod mounts. The default user is off and "app" may run everything
// except @admin and MODULE (ADR-0154 Decision 9; spike C3 found -@dangerous too strict, it takes
// INFO away). It holds only the password's SHA-256, so the mounted file is not a copy of the credential.
func ACLFile(password string) []byte {
	sum := sha256.Sum256([]byte(password))
	return []byte("user default off\n" +
		"user " + UserName + " on #" + hex.EncodeToString(sum[:]) + " ~* &* +@all -@admin -module\n")
}

// Generate issues a new CA and server certificate and builds both Secrets for the password.
func Generate(s Store, password string, now time.Time) (Material, error) {
	ca, cert, key, err := issue(s, now)
	if err != nil {
		return Material{}, err
	}
	return Material{
		Conn: map[string][]byte{
			KeyPassword: []byte(password),
			KeyHost:     []byte(s.Host()),
			KeyPort:     []byte(strconv.Itoa(Port)),
			KeyURI:      []byte(s.URI(password)),
			KeyCA:       ca,
		},
		Server: map[string][]byte{KeyACL: ACLFile(password), KeyCert: cert, KeyPrivate: key, KeyCA: ca},
	}, nil
}

// Rotate returns m with the password replaced: the connection Secret's password and URI and the
// server Secret's ACL file. The CA, certificate and key stay, so clients keep trusting the server.
// m is not changed.
func Rotate(s Store, m Material, password string) Material {
	conn, server := maps.Clone(m.Conn), maps.Clone(m.Server)
	conn[KeyPassword] = []byte(password)
	conn[KeyURI] = []byte(s.URI(password))
	server[KeyACL] = ACLFile(password)
	return Material{Conn: conn, Server: server}
}

// Current says whether existing Secrets still agree: the server presents the CA clients were given,
// its ACL file holds the connection Secret's password, and the URI names this store. If not, the
// caller regenerates with the same password.
func Current(s Store, conn, server map[string][]byte) bool {
	pw := string(conn[KeyPassword])
	return pw != "" &&
		len(server[KeyCert]) > 0 && len(server[KeyPrivate]) > 0 &&
		bytes.Equal(server[KeyACL], ACLFile(pw)) &&
		len(conn[KeyCA]) > 0 && bytes.Equal(server[KeyCA], conn[KeyCA]) &&
		string(conn[KeyHost]) == s.Host() &&
		string(conn[KeyURI]) == s.URI(pw)
}

// issue makes a CA and a server certificate for the store's Service names. Each KVStore has its
// own CA, so one store's CA never vouches for another.
func issue(s Store, now time.Time) (caPEM, certPEM, keyPEM []byte, err error) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("generate CA key: %w", err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          serial(),
		Subject:               pkix.Name{CommonName: s.ID + " ca"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(certValidity),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("issue CA: %w", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		return nil, nil, nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("generate server key: %w", err)
	}
	host := s.Host()
	tmpl := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{s.Name, s.Name + "." + s.Namespace, host, host + ".cluster.local"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(certValidity),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, caKey)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("issue server certificate: %w", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), nil
}

func serial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		// crypto/rand failing means the platform cannot issue anything; there is no recovery.
		panic(fmt.Sprintf("kvsecret: random serial: %v", err))
	}
	return n
}
