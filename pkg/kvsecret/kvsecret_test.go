package kvsecret

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

var store = Store{ID: "kv-abcdefghij", Name: "sessions", Namespace: "env-e1"}

func generate(t *testing.T) (Material, string) {
	t.Helper()
	pw, err := NewPassword()
	require.NoError(t, err)
	m, err := Generate(store, pw, time.Now())
	require.NoError(t, err)
	return m, pw
}

func TestGenerate_connectionSecretHoldsThePasswordURIAndCA(t *testing.T) {
	// Act
	m, pw := generate(t)

	// Assert
	require.GreaterOrEqual(t, len(pw), 32)
	require.Equal(t, "rediss://app:"+pw+"@sessions.env-e1.svc:6379", string(m.Conn[KeyURI]))
	require.Equal(t, "sessions.env-e1.svc", string(m.Conn[KeyHost]))
	require.Equal(t, "6379", string(m.Conn[KeyPort]))
	require.Equal(t, pw, string(m.Conn[KeyPassword]))
	require.NotEmpty(t, m.Conn[KeyCA])
}

func TestGenerate_serverSecretHoldsAHashedACLAndACertificateTheCAIssued(t *testing.T) {
	// Act
	m, pw := generate(t)

	// Assert: the plaintext password is not in the file the Pod mounts
	acl := string(m.Server[KeyACL])
	require.NotContains(t, acl, pw)
	sum := sha256.Sum256([]byte(pw))
	require.Contains(t, acl, "user app on #"+hex.EncodeToString(sum[:]))
	require.Contains(t, acl, "user default off")
	require.Contains(t, acl, "-@admin -module")
	// the certificate verifies against the CA clients receive, for the Service host
	pair, err := tls.X509KeyPair(m.Server[KeyCert], m.Server[KeyPrivate])
	require.NoError(t, err)
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	require.NoError(t, err)
	pool := x509.NewCertPool()
	require.True(t, pool.AppendCertsFromPEM(m.Conn[KeyCA]))
	for _, host := range []string{"sessions.env-e1.svc", "sessions"} {
		_, err = leaf.Verify(x509.VerifyOptions{DNSName: host, Roots: pool})
		require.NoError(t, err, host)
	}
	require.Equal(t, m.Conn[KeyCA], m.Server[KeyCA])
}

func TestEachStoreHasItsOwnCA(t *testing.T) {
	a, _ := generate(t)
	b, _ := generate(t)

	require.NotEqual(t, a.Conn[KeyCA], b.Conn[KeyCA])
}

func TestCurrent_trueForAMatchingPairAndFalseOnceTheyDiverge(t *testing.T) {
	m, _ := generate(t)
	other, _ := generate(t)
	cases := map[string]struct {
		conn, server map[string][]byte
		want         bool
	}{
		"matching pair":          {m.Conn, m.Server, true},
		"server from another CA": {m.Conn, other.Server, false},
		"server secret missing":  {m.Conn, nil, false},
		"conn secret missing":    {nil, m.Server, false},
		"conn has no password": {map[string][]byte{KeyCA: m.Conn[KeyCA], KeyURI: m.Conn[KeyURI], KeyHost: m.Conn[KeyHost]},
			m.Server, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.want, Current(store, tc.conn, tc.server))
		})
	}
}

func TestCurrent_falseWhenTheStoreMovedToAnotherHost(t *testing.T) {
	m, _ := generate(t)
	moved := Store{ID: store.ID, Name: "renamed", Namespace: store.Namespace}

	require.False(t, Current(moved, m.Conn, m.Server))
}

func TestRotate_replacesOnlyThePasswordAndWhatEmbedsIt(t *testing.T) {
	// Arrange
	m, oldPW := generate(t)
	newPW, err := NewPassword()
	require.NoError(t, err)

	// Act
	got := Rotate(store, m, newPW)

	// Assert
	require.NotEqual(t, oldPW, newPW)
	require.Equal(t, newPW, string(got.Conn[KeyPassword]))
	require.Equal(t, "rediss://app:"+newPW+"@sessions.env-e1.svc:6379", string(got.Conn[KeyURI]))
	require.Equal(t, ACLFile(newPW), got.Server[KeyACL])
	require.Equal(t, m.Conn[KeyCA], got.Conn[KeyCA], "clients keep trusting the same CA")
	require.Equal(t, m.Server[KeyCert], got.Server[KeyCert])
	require.Equal(t, m.Server[KeyPrivate], got.Server[KeyPrivate])
	require.True(t, Current(store, got.Conn, got.Server))
}

func TestRotate_doesNotChangeTheInputMaps(t *testing.T) {
	// Arrange
	m, oldPW := generate(t)

	// Act
	_ = Rotate(store, m, "another-password")

	// Assert
	require.Equal(t, oldPW, string(m.Conn[KeyPassword]))
	require.Equal(t, ACLFile(oldPW), m.Server[KeyACL])
}

func TestConnectionURI_hasNoPassword(t *testing.T) {
	require.Equal(t, "rediss://app@sessions.env-e1.svc:6379", store.URI(""))
}

func TestConnSecretNameAndKeysAgreeWithTheKVRefAPI(t *testing.T) {
	// The CRD package cannot import this one, so the two spellings are pinned together here.
	require.Equal(t, ConnSecretName("kv-abcdefghij"), paasv1beta1.KVConnSecretName("kv-abcdefghij"))
	allowed := map[string]bool{}
	for _, k := range paasv1beta1.KVCredentialKeys {
		allowed[string(k)] = true
	}
	for _, key := range []string{KeyURI, KeyHost, KeyPort, KeyPassword, KeyCA} {
		require.True(t, allowed[key], "kv_ref key %q must be a key of the connection Secret", key)
	}
	require.Len(t, paasv1beta1.KVCredentialKeys, 5)
	require.NotContains(t, allowed, KeyPrivate, "the server's private key is never exposable")
}
