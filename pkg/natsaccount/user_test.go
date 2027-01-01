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

func publisherRequest(keys natsaccount.AccountKeys, userPub string) natsaccount.UserRequest {
	return natsaccount.UserRequest{
		AccountPublicKey: keys.AccountPublicKey,
		SigningKeyRef:    keys.SigningKeyRef,
		UserPublicKey:    userPub,
		Role:             natsaccount.RolePublisher,
		Topic:            "orders",
	}
}

func subscriberRequest(keys natsaccount.AccountKeys, userPub string) natsaccount.UserRequest {
	req := publisherRequest(keys, userPub)
	req.Role = natsaccount.RoleSubscriber
	req.Subscription = "billing"
	return req
}

func TestIssueUserJWT_PublisherGetsThePublisherTemplateBoundToTheCallersKey(t *testing.T) {
	ctx := context.Background()
	signer, _ := newSigner(t)
	_, keys := newAccountSpec(t, signer)
	userPub := newUserPub(t)

	cred, err := natsaccount.IssueUserJWT(ctx, signer, publisherRequest(keys, userPub), testNow)
	require.NoError(t, err)

	claims, err := jwt.DecodeUserClaims(cred.JWT)
	require.NoError(t, err)
	require.Equal(t, userPub, claims.Subject)
	require.Equal(t, keys.SigningPublicKey, claims.Issuer)
	require.Equal(t, keys.AccountPublicKey, claims.IssuerAccount)
	require.WithinDuration(t, time.Now(), time.Unix(claims.IssuedAt, 0), 10*time.Second)
	require.False(t, claims.BearerToken, "NKey signature at connect time is mandatory")
	require.ElementsMatch(t, []string{"t.orders", "$JS.API.STREAM.INFO.orders"}, []string(claims.Pub.Allow))
	require.ElementsMatch(t, []string{natsaccount.InboxPrefix(userPub) + ".>"}, []string(claims.Sub.Allow))
	require.Empty(t, claims.Pub.Deny)
	require.Empty(t, claims.Sub.Deny)
}

func TestIssueUserJWT_SubscriberGetsTheSubscriberTemplate(t *testing.T) {
	ctx := context.Background()
	signer, _ := newSigner(t)
	_, keys := newAccountSpec(t, signer)

	userPub := newUserPub(t)
	cred, err := natsaccount.IssueUserJWT(ctx, signer, subscriberRequest(keys, userPub), testNow)
	require.NoError(t, err)

	claims, err := jwt.DecodeUserClaims(cred.JWT)
	require.NoError(t, err)
	want, err := natsaccount.SubscriberPermissions("orders", "billing", userPub)
	require.NoError(t, err)
	require.ElementsMatch(t, want.PubAllow, []string(claims.Pub.Allow))
	require.ElementsMatch(t, want.SubAllow, []string(claims.Sub.Allow))
}

func TestIssueUserJWT_TTLDefaultsToOneHourAndExpiresAtIsReturned(t *testing.T) {
	ctx := context.Background()
	signer, _ := newSigner(t)
	_, keys := newAccountSpec(t, signer)

	cred, err := natsaccount.IssueUserJWT(ctx, signer, publisherRequest(keys, newUserPub(t)), testNow)
	require.NoError(t, err)

	claims, err := jwt.DecodeUserClaims(cred.JWT)
	require.NoError(t, err)
	require.Equal(t, testNow.Add(time.Hour).Unix(), claims.Expires)
	require.Equal(t, testNow.Add(time.Hour), cred.ExpiresAt)
}

func TestIssueUserJWT_HonorsTTLUpToTheMaximum(t *testing.T) {
	ctx := context.Background()
	signer, _ := newSigner(t)
	_, keys := newAccountSpec(t, signer)
	req := publisherRequest(keys, newUserPub(t))
	req.TTL = natsaccount.MaxTTL

	cred, err := natsaccount.IssueUserJWT(ctx, signer, req, testNow)

	require.NoError(t, err)
	require.Equal(t, testNow.Add(24*time.Hour), cred.ExpiresAt)
}

func TestIssueUserJWT_RejectsInvalidRequests(t *testing.T) {
	ctx := context.Background()
	signer, _ := newSigner(t)
	_, keys := newAccountSpec(t, signer)
	accountKP, _ := nkeys.CreateAccount()
	accountPub, _ := accountKP.PublicKey()
	userKP, _ := nkeys.CreateUser()
	userSeed, _ := userKP.Seed()

	cases := map[string]struct {
		mutate func(r *natsaccount.UserRequest)
		want   error
	}{
		"account key as user key":       {func(r *natsaccount.UserRequest) { r.UserPublicKey = accountPub }, natsaccount.ErrInvalidUserKey},
		"seed instead of public key":    {func(r *natsaccount.UserRequest) { r.UserPublicKey = string(userSeed) }, natsaccount.ErrInvalidUserKey},
		"garbage key":                   {func(r *natsaccount.UserRequest) { r.UserPublicKey = "not-a-key" }, natsaccount.ErrInvalidUserKey},
		"empty key":                     {func(r *natsaccount.UserRequest) { r.UserPublicKey = "" }, natsaccount.ErrInvalidUserKey},
		"ttl above the maximum":         {func(r *natsaccount.UserRequest) { r.TTL = natsaccount.MaxTTL + time.Second }, natsaccount.ErrInvalidTTL},
		"negative ttl":                  {func(r *natsaccount.UserRequest) { r.TTL = -time.Minute }, natsaccount.ErrInvalidTTL},
		"unspecified role":              {func(r *natsaccount.UserRequest) { r.Role = "" }, natsaccount.ErrInvalidRole},
		"unknown role":                  {func(r *natsaccount.UserRequest) { r.Role = "ADMIN" }, natsaccount.ErrInvalidRole},
		"publisher with a subscription": {func(r *natsaccount.UserRequest) { r.Subscription = "billing" }, natsaccount.ErrInvalidRole},
		"bad topic name":                {func(r *natsaccount.UserRequest) { r.Topic = "orders.>" }, natsaccount.ErrInvalidName},
		"missing account key":           {func(r *natsaccount.UserRequest) { r.AccountPublicKey = "" }, natsaccount.ErrInvalidAccountKey},
		"user key as account key":       {func(r *natsaccount.UserRequest) { r.AccountPublicKey = newUserPub(t) }, natsaccount.ErrInvalidAccountKey},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			req := publisherRequest(keys, newUserPub(t))
			tc.mutate(&req)

			_, err := natsaccount.IssueUserJWT(ctx, signer, req, testNow)

			require.ErrorIs(t, err, tc.want)
		})
	}
}

func TestIssueUserJWT_SubscriberNeedsValidTopicAndSubscriptionNames(t *testing.T) {
	ctx := context.Background()
	signer, _ := newSigner(t)
	_, keys := newAccountSpec(t, signer)
	for name, mutate := range map[string]func(r *natsaccount.UserRequest){
		"missing subscription":  func(r *natsaccount.UserRequest) { r.Subscription = "" },
		"wildcard subscription": func(r *natsaccount.UserRequest) { r.Subscription = "*" },
		"missing topic":         func(r *natsaccount.UserRequest) { r.Topic = "" },
	} {
		t.Run(name, func(t *testing.T) {
			req := subscriberRequest(keys, newUserPub(t))
			mutate(&req)

			_, err := natsaccount.IssueUserJWT(ctx, signer, req, testNow)

			require.ErrorIs(t, err, natsaccount.ErrInvalidName)
		})
	}
}
