package natsaccount_test

import (
	"context"
	"testing"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nkeys"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/natsaccount"
)

var testNow = time.Date(2026, 10, 12, 9, 0, 0, 0, time.UTC)

func testLimits() natsaccount.AccountLimits {
	return natsaccount.AccountLimits{
		MaxConnections:  100,
		MaxPayloadBytes: 1 << 20,
		MaxStreams:      10,
		MaxConsumers:    50,
	}
}

func newAccountSpec(t *testing.T, signer *natsaccount.KeySigner) (natsaccount.AccountSpec, natsaccount.AccountKeys) {
	t.Helper()
	keys, err := signer.NewAccountKeys(context.Background())
	require.NoError(t, err)
	return natsaccount.AccountSpec{
		Name:        "project-1",
		PublicKey:   keys.AccountPublicKey,
		SigningKeys: []string{keys.SigningPublicKey},
		Limits:      testLimits(),
	}, keys
}

func TestEncodeAccountJWT_CarriesLimitsSigningKeyAndOperatorSignature(t *testing.T) {
	ctx := context.Background()
	signer, _ := newSigner(t)
	spec, keys := newAccountSpec(t, signer)

	token, err := natsaccount.EncodeAccountJWT(ctx, signer, spec, testNow)
	require.NoError(t, err)

	claims, err := jwt.DecodeAccountClaims(token)
	require.NoError(t, err)
	require.Equal(t, signer.OperatorPublicKey(), claims.Issuer)
	require.Equal(t, keys.AccountPublicKey, claims.Subject)
	require.Equal(t, "project-1", claims.Name)
	require.True(t, claims.SigningKeys.Contains(keys.SigningPublicKey))
	require.Equal(t, int64(100), claims.Limits.Conn)
	require.Equal(t, int64(1<<20), claims.Limits.Payload)
	js := claims.Limits.JetStreamLimits
	require.Equal(t, int64(10), js.Streams)
	require.Equal(t, int64(50), js.Consumer)
	require.Equal(t, int64(jwt.NoLimit), js.DiskStorage, "a disk limit would cap the number of Projects")
	require.Equal(t, int64(0), js.MemoryStorage, "memory storage stays disabled: Streams are file-backed")
	require.True(t, js.MaxBytesRequired, "a Stream without max_bytes could outgrow the quota")
	// jwtのEncodeはIssuedAtを壁時計で上書きする(revocationの比較基準もこの値)。
	require.WithinDuration(t, time.Now(), time.Unix(claims.IssuedAt, 0), 10*time.Second)
}

func TestEncodeAccountJWT_EncodesRevocationsPerUserKey(t *testing.T) {
	ctx := context.Background()
	signer, _ := newSigner(t)
	spec, _ := newAccountSpec(t, signer)
	revoked := newUserPub(t)
	other := newUserPub(t)
	revokedAt := testNow.Add(-time.Minute)
	spec.Revocations = map[string]time.Time{revoked: revokedAt}

	token, err := natsaccount.EncodeAccountJWT(ctx, signer, spec, testNow)
	require.NoError(t, err)

	claims, err := jwt.DecodeAccountClaims(token)
	require.NoError(t, err)
	require.True(t, claims.Revocations.IsRevoked(revoked, revokedAt))
	require.True(t, claims.Revocations.IsRevoked(revoked, revokedAt.Add(-time.Hour)), "tokens issued before the revocation are void")
	require.False(t, claims.Revocations.IsRevoked(revoked, revokedAt.Add(time.Hour)), "a token issued after the revocation is valid again")
	require.False(t, claims.Revocations.IsRevoked(other, revokedAt))
}

func TestEncodeAccountJWT_RejectsInvalidSpecs(t *testing.T) {
	ctx := context.Background()
	signer, _ := newSigner(t)
	valid, keys := newAccountSpec(t, signer)
	userPub := newUserPub(t)

	cases := map[string]func(s *natsaccount.AccountSpec){
		"account key is not an account key": func(s *natsaccount.AccountSpec) { s.PublicKey = userPub },
		"no signing key":                    func(s *natsaccount.AccountSpec) { s.SigningKeys = nil },
		"signing key is not an account key": func(s *natsaccount.AccountSpec) { s.SigningKeys = []string{userPub} },
		"zero connections":                  func(s *natsaccount.AccountSpec) { s.Limits.MaxConnections = 0 },
		"unlimited payload":                 func(s *natsaccount.AccountSpec) { s.Limits.MaxPayloadBytes = -1 },
		"zero streams":                      func(s *natsaccount.AccountSpec) { s.Limits.MaxStreams = 0 },
		"zero consumers":                    func(s *natsaccount.AccountSpec) { s.Limits.MaxConsumers = 0 },
		"revocation of a non-user key": func(s *natsaccount.AccountSpec) {
			s.Revocations = map[string]time.Time{keys.AccountPublicKey: testNow}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			spec := valid
			mutate(&spec)

			_, err := natsaccount.EncodeAccountJWT(ctx, signer, spec, testNow)

			require.Error(t, err)
		})
	}
}

func TestEncodeAccountJWT_DoesNotMutateTheCallersRevocationMap(t *testing.T) {
	ctx := context.Background()
	signer, _ := newSigner(t)
	spec, _ := newAccountSpec(t, signer)
	spec.Revocations = map[string]time.Time{newUserPub(t): testNow}

	_, err := natsaccount.EncodeAccountJWT(ctx, signer, spec, testNow)

	require.NoError(t, err)
	require.Len(t, spec.Revocations, 1)
}

func newUserPub(t *testing.T) string {
	t.Helper()
	kp, err := nkeys.CreateUser()
	require.NoError(t, err)
	pub, err := kp.PublicKey()
	require.NoError(t, err)
	return pub
}

func TestEncodeAccountJWT_SuspendedAllowsNoConnectionsButKeepsOtherLimits(t *testing.T) {
	ctx := context.Background()
	signer, _ := newSigner(t)
	spec, _ := newAccountSpec(t, signer)
	spec.Suspended = true

	token, err := natsaccount.EncodeAccountJWT(ctx, signer, spec, testNow)
	require.NoError(t, err)

	claims, err := jwt.DecodeAccountClaims(token)
	require.NoError(t, err)
	require.Equal(t, int64(0), claims.Limits.Conn)
	require.Equal(t, testLimits().MaxStreams, claims.Limits.Streams)
}
