package natsaccount_test

import (
	"testing"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nkeys"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/natsaccount"
)

// allows reports whether any of the allow patterns matches the literal subject,
// using the NATS server's own matcher so the test cannot drift from NATS
// semantics.
func allows(patterns []string, subject string) bool {
	for _, p := range patterns {
		if server.SubjectsCollide(p, subject) {
			return true
		}
	}
	return false
}

// holderKey and otherKey are two distinct valid NKey user public keys.
var holderKey, otherKey = newUserKey(), newUserKey()

func newUserKey() string {
	kp, err := nkeys.CreateUser()
	if err != nil {
		panic(err)
	}
	pub, err := kp.PublicKey()
	if err != nil {
		panic(err)
	}
	return pub
}

// TestPermissions_ReplyInboxIsPerHolder pins SEC-014: a credential may only
// receive replies on its own inbox, so another holder of the same Account
// cannot intercept pull batches or publish acks.
func TestPermissions_ReplyInboxIsPerHolder(t *testing.T) {
	pub, err := natsaccount.PublisherPermissions("orders", holderKey)
	require.NoError(t, err)
	sub, err := natsaccount.SubscriberPermissions("orders", "billing", holderKey)
	require.NoError(t, err)

	prefix := natsaccount.InboxPrefix(holderKey)
	require.Equal(t, "_INBOX."+holderKey, prefix)
	for _, p := range []natsaccount.Permissions{pub, sub} {
		require.True(t, allows(p.SubAllow, prefix+".reply"))
		require.False(t, allows(p.SubAllow, natsaccount.InboxPrefix(otherKey)+".reply"), "another holder's inbox")
		require.False(t, allows(p.SubAllow, "_INBOX.reply"), "the shared inbox namespace")
	}
}

func TestPermissions_RejectInvalidUserKey(t *testing.T) {
	for _, bad := range []string{"", "not-a-key", "_INBOX.>"} {
		_, pubErr := natsaccount.PublisherPermissions("orders", bad)
		require.ErrorIs(t, pubErr, natsaccount.ErrInvalidUserKey, bad)
		_, subErr := natsaccount.SubscriberPermissions("orders", "billing", bad)
		require.ErrorIs(t, subErr, natsaccount.ErrInvalidUserKey, bad)
	}
}

func TestPublisherPermissions_GrantsOnlyPublishToItsOwnTopic(t *testing.T) {
	p, err := natsaccount.PublisherPermissions("orders", holderKey)
	require.NoError(t, err)

	for _, subject := range []string{"t.orders", "$JS.API.STREAM.INFO.orders"} {
		require.True(t, allows(p.PubAllow, subject), "should publish to %s", subject)
	}
	for _, subject := range []string{
		"t.orders2", "t.order", "t.orders.x", "t.other", "t",
		"$JS.API.STREAM.INFO.other", "$JS.API.STREAM.INFO.orders2",
		"$JS.API.STREAM.CREATE.orders", "$JS.API.STREAM.DELETE.orders", "$JS.API.STREAM.PURGE.orders",
		"$JS.API.STREAM.UPDATE.orders", "$JS.API.STREAM.LIST", "$JS.API.STREAM.NAMES",
		"$JS.API.CONSUMER.MSG.NEXT.orders.billing", "$JS.API.CONSUMER.CREATE.orders",
		"$JS.API.CONSUMER.DURABLE.CREATE.orders.billing", "$JS.API.INFO",
		"$SYS.REQ.ACCOUNT.PING.CONNZ", "$SYS.REQ.SERVER.PING", "_INBOX.abc", "orders",
	} {
		require.False(t, allows(p.PubAllow, subject), "must not publish to %s", subject)
	}
}

func TestPublisherPermissions_CannotReadTheDataItPublishes(t *testing.T) {
	p, err := natsaccount.PublisherPermissions("orders", holderKey)
	require.NoError(t, err)

	require.True(t, allows(p.SubAllow, "_INBOX."+holderKey+".reply"), "publish acks arrive on an inbox")
	for _, subject := range []string{"t.orders", "t.other", "$JS.EVENT.ADVISORY.CONSUMER.MAX_DELIVERIES.orders.billing", "$SYS.ACCOUNT.x.CONNECT"} {
		require.False(t, allows(p.SubAllow, subject), "must not subscribe to %s", subject)
	}
}

func TestSubscriberPermissions_GrantsOnlyItsOwnConsumer(t *testing.T) {
	p, err := natsaccount.SubscriberPermissions("orders", "billing", holderKey)
	require.NoError(t, err)

	for _, subject := range []string{
		"$JS.API.CONSUMER.MSG.NEXT.orders.billing",
		"$JS.API.CONSUMER.INFO.orders.billing",
		// ACK応答subject v1(nats-server 2.15の既定): $JS.ACK.<stream>.<consumer>.<delivered>.<sseq>.<cseq>.<ts>.<pending>
		"$JS.ACK.orders.billing.1.2.3.1700000000.0",
		// v2(feature flag js_ack_fc_v2): $JS.ACK.<domain>.<account hash>.<stream>.<consumer>.<delivered>.<sseq>.<cseq>.<ts>.<pending>
		"$JS.ACK._.ABCDEF12.orders.billing.1.2.3.1700000000.0",
		"$JS.ACK.dom.ABCDEF12.orders.billing.1.2.3.1700000000.0",
	} {
		require.True(t, allows(p.PubAllow, subject), "should publish to %s", subject)
	}
	for _, subject := range []string{
		"$JS.API.CONSUMER.MSG.NEXT.orders.billing2", "$JS.API.CONSUMER.MSG.NEXT.orders.other",
		"$JS.API.CONSUMER.MSG.NEXT.other.billing", "$JS.API.CONSUMER.INFO.orders.other",
		"$JS.API.CONSUMER.DELETE.orders.billing", "$JS.API.CONSUMER.DURABLE.CREATE.orders.billing",
		"$JS.API.CONSUMER.CREATE.orders", "$JS.API.CONSUMER.LIST.orders", "$JS.API.CONSUMER.NAMES.orders",
		"$JS.API.STREAM.INFO.orders", "$JS.API.STREAM.DELETE.orders", "$JS.API.STREAM.PURGE.orders",
		"$JS.API.STREAM.MSG.DELETE.orders", "$JS.API.STREAM.MSG.GET.orders",
		// 別のStream・Consumerのackを送って他人の配信を操作できてはいけない。
		"$JS.ACK._.ABCDEF12.orders.other.1.2.3.1700000000.0",
		"$JS.ACK._.ABCDEF12.other.billing.1.2.3.1700000000.0",
		"$JS.ACK._.ABCDEF12.orders.billing2.1.2.3.1700000000.0",
		"$JS.ACK.orders.other.1.2.3.1700000000.0",
		"$JS.ACK.other.billing.1.2.3.1700000000.0",
		"$JS.ACK.orders.billing2.1.2.3.1700000000.0",
		"t.orders", "t.other", "_INBOX.abc", "$SYS.REQ.SERVER.PING",
	} {
		require.False(t, allows(p.PubAllow, subject), "must not publish to %s", subject)
	}
}

func TestSubscriberPermissions_ReceivesOnlyOnInbox(t *testing.T) {
	p, err := natsaccount.SubscriberPermissions("orders", "billing", holderKey)
	require.NoError(t, err)

	require.True(t, allows(p.SubAllow, natsaccount.InboxPrefix(holderKey)+".reply"))
	for _, subject := range []string{"t.orders", "t.other", "$JS.EVENT.ADVISORY.CONSUMER.MAX_DELIVERIES.orders.billing", "$SYS.ACCOUNT.x.CONNECT"} {
		require.False(t, allows(p.SubAllow, subject), "must not subscribe to %s", subject)
	}
}

func TestPermissions_NeverContainWildcardsBeyondTheFixedTails(t *testing.T) {
	pub, err := natsaccount.PublisherPermissions("orders", holderKey)
	require.NoError(t, err)
	sub, err := natsaccount.SubscriberPermissions("orders", "billing", holderKey)
	require.NoError(t, err)

	var all []string
	all = append(all, pub.PubAllow...)
	all = append(all, pub.SubAllow...)
	all = append(all, sub.PubAllow...)
	all = append(all, sub.SubAllow...)
	for _, pattern := range all {
		switch pattern {
		case natsaccount.InboxPrefix(holderKey) + ".>":
		case "$JS.ACK.orders.billing.>", "$JS.ACK.*.*.orders.billing.>":
		default:
			require.NotContains(t, pattern, "*", pattern)
			require.NotContains(t, pattern, ">", pattern)
		}
	}
}

func TestPermissions_RejectInvalidNamesBeforeBuildingSubjects(t *testing.T) {
	for _, bad := range []string{"", "orders.>", "a.b", "*", "Orders", "a b"} {
		_, pubErr := natsaccount.PublisherPermissions(bad, holderKey)
		require.ErrorIs(t, pubErr, natsaccount.ErrInvalidName, bad)
		_, subErr := natsaccount.SubscriberPermissions(bad, "billing", holderKey)
		require.ErrorIs(t, subErr, natsaccount.ErrInvalidName, bad)
		_, subErr = natsaccount.SubscriberPermissions("orders", bad, holderKey)
		require.ErrorIs(t, subErr, natsaccount.ErrInvalidName, bad)
	}
}

func TestStreamSubject_PrefixesTopicName(t *testing.T) {
	require.Equal(t, "t.orders", natsaccount.StreamSubject("orders"))
}
