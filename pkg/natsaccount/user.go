package natsaccount

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nkeys"
)

const (
	// DefaultTTL is the lifetime of a user JWT when the caller does not ask for one.
	DefaultTTL = time.Hour
	// MaxTTL is the longest user JWT lifetime (pubsub-service-design.md 5.2).
	MaxTTL = 24 * time.Hour
)

// Role is the data-plane role of a credential.
type Role string

const (
	// RolePublisher may publish to one Topic.
	RolePublisher Role = "PUBLISHER"
	// RoleSubscriber may consume one Subscription.
	RoleSubscriber Role = "SUBSCRIBER"
)

var (
	// ErrInvalidUserKey is returned for a public key that is not an NKey user key.
	ErrInvalidUserKey = errors.New("natsaccount: invalid user public key")
	// ErrInvalidTTL is returned for a negative or over-long credential lifetime.
	ErrInvalidTTL = errors.New("natsaccount: invalid ttl")
	// ErrInvalidRole is returned for an unknown role or a role/target mismatch.
	ErrInvalidRole = errors.New("natsaccount: invalid role")
)

// UserRequest asks for one user JWT. The private key of UserPublicKey never
// reaches the service: the holder proves possession by signing the server nonce
// at connect time.
type UserRequest struct {
	AccountPublicKey string
	SigningKeyRef    string
	UserPublicKey    string
	Role             Role
	// Topic is required for both roles; Subscription only for RoleSubscriber.
	Topic        string
	Subscription string
	// TTL defaults to DefaultTTL when zero.
	TTL time.Duration
}

// UserCredential is an issued user JWT and when it stops being valid.
type UserCredential struct {
	JWT       string
	ExpiresAt time.Time
}

// IssueUserJWT validates req, derives the least-privilege subjects of its role
// and signs a non-bearer user JWT with the Account's signing key. now fixes the
// expiry; the jwt library stamps iat from the wall clock.
func IssueUserJWT(ctx context.Context, signer Signer, req UserRequest, now time.Time) (UserCredential, error) {
	if !nkeys.IsValidPublicUserKey(req.UserPublicKey) {
		return UserCredential{}, ErrInvalidUserKey
	}
	if !nkeys.IsValidPublicAccountKey(req.AccountPublicKey) {
		return UserCredential{}, ErrInvalidAccountKey
	}
	ttl, err := resolveTTL(req.TTL)
	if err != nil {
		return UserCredential{}, err
	}
	perms, err := permissionsFor(req)
	if err != nil {
		return UserCredential{}, err
	}

	expires := now.Add(ttl).Truncate(time.Second)
	claims := jwt.NewUserClaims(req.UserPublicKey)
	claims.IssuerAccount = req.AccountPublicKey
	claims.Expires = expires.Unix()
	claims.BearerToken = false
	claims.Pub.Allow.Add(perms.PubAllow...)
	claims.Sub.Allow.Add(perms.SubAllow...)

	token, err := signer.SignUser(ctx, req.SigningKeyRef, claims)
	if err != nil {
		return UserCredential{}, err
	}
	return UserCredential{JWT: token, ExpiresAt: expires}, nil
}

func resolveTTL(ttl time.Duration) (time.Duration, error) {
	switch {
	case ttl == 0:
		return DefaultTTL, nil
	case ttl < 0 || ttl > MaxTTL:
		return 0, fmt.Errorf("%w: must be between 0 (default %s) and %s", ErrInvalidTTL, DefaultTTL, MaxTTL)
	}
	return ttl, nil
}

func permissionsFor(req UserRequest) (Permissions, error) {
	switch req.Role {
	case RolePublisher:
		if req.Subscription != "" {
			return Permissions{}, fmt.Errorf("%w: a publisher targets a topic, not a subscription", ErrInvalidRole)
		}
		return PublisherPermissions(req.Topic, req.UserPublicKey)
	case RoleSubscriber:
		return SubscriberPermissions(req.Topic, req.Subscription, req.UserPublicKey)
	default:
		return Permissions{}, fmt.Errorf("%w: %q", ErrInvalidRole, req.Role)
	}
}
