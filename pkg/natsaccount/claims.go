package natsaccount

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nkeys"
)

// ErrInvalidAccountKey is returned for an Account public key that is not an
// NKey account key.
var ErrInvalidAccountKey = errors.New("natsaccount: invalid account public key")

// AccountLimits are the per-Project caps written into the Account JWT, derived
// from project_quotas (pubsub-service-design.md 4). Every field must be
// positive. Storage is not among them: EncodeAccountJWT explains why.
type AccountLimits struct {
	MaxConnections  int64
	MaxPayloadBytes int64
	MaxStreams      int64
	MaxConsumers    int64
}

// AccountSpec is the desired content of one Project's Account JWT.
type AccountSpec struct {
	// Name is a human-readable label (the Project id).
	Name        string
	PublicKey   string
	SigningKeys []string
	Limits      AccountLimits
	// Revocations maps a revoked user public key to when it was revoked; user
	// JWTs issued at or before that moment are void.
	Revocations map[string]time.Time
	// Suspended sets the connection limit to 0, so the server drops every
	// client of the Account and accepts no new one. Streams are kept.
	Suspended bool
}

func (l AccountLimits) validate() error {
	for name, v := range map[string]int64{
		"connections": l.MaxConnections, "payload": l.MaxPayloadBytes, "streams": l.MaxStreams,
		"consumers": l.MaxConsumers,
	} {
		if v <= 0 {
			return fmt.Errorf("natsaccount: account limit %s must be positive, got %d", name, v)
		}
	}
	return nil
}

func (s AccountSpec) validate() error {
	if !nkeys.IsValidPublicAccountKey(s.PublicKey) {
		return ErrInvalidAccountKey
	}
	if len(s.SigningKeys) == 0 {
		return errors.New("natsaccount: account needs at least one signing key")
	}
	for _, k := range s.SigningKeys {
		if !nkeys.IsValidPublicAccountKey(k) {
			return fmt.Errorf("natsaccount: signing key %q is not an account key", k)
		}
	}
	for k := range s.Revocations {
		if !nkeys.IsValidPublicUserKey(k) {
			return fmt.Errorf("natsaccount: revocation key %q is not a user key", k)
		}
	}
	return s.Limits.validate()
}

// EncodeAccountJWT builds and signs the Account JWT for spec. JetStream is
// enabled with file storage only (memory storage stays 0) and MaxBytesRequired,
// so every Stream carries a byte cap, which the server reserves of its own storage.
// The Account itself has no disk limit: a single server would set the whole of it
// aside for every Account and so cap how many Projects it takes; pubsub-admin
// bounds the total of a Project's Topics instead. The jwt
// library stamps iat from the wall clock; now is accepted for symmetry with
// IssueUserJWT and for callers that want a single injected clock.
func EncodeAccountJWT(ctx context.Context, signer Signer, spec AccountSpec, _ time.Time) (string, error) {
	if err := spec.validate(); err != nil {
		return "", err
	}
	claims := jwt.NewAccountClaims(spec.PublicKey)
	claims.Name = spec.Name
	claims.SigningKeys.Add(spec.SigningKeys...)
	claims.Limits.Conn = spec.Limits.MaxConnections
	if spec.Suspended {
		claims.Limits.Conn = 0
	}
	claims.Limits.Payload = spec.Limits.MaxPayloadBytes
	claims.Limits.JetStreamLimits = jwt.JetStreamLimits{
		DiskStorage:      jwt.NoLimit,
		Streams:          spec.Limits.MaxStreams,
		Consumer:         spec.Limits.MaxConsumers,
		MaxBytesRequired: true,
	}
	if len(spec.Revocations) > 0 {
		claims.Revocations = jwt.RevocationList{}
		for key, at := range spec.Revocations {
			claims.Revocations.Revoke(key, at)
		}
	}
	return signer.SignAccount(ctx, claims)
}
