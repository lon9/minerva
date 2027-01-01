package natsaccount

import (
	"fmt"

	"github.com/nats-io/nkeys"

	"github.com/lon9/minerva/pkg/natsinbox"
)

// Permissions are the subject allow lists of one user. Nothing else is allowed:
// the deny lists stay empty because the allow lists are already minimal.
type Permissions struct {
	PubAllow []string
	SubAllow []string
}

const (
	// subjectPrefix namespaces Topic data subjects (pubsub-service-design.md 4).
	subjectPrefix = "t."
)

// InboxPrefix is the only reply-subject prefix a credential may receive on: the
// holder's own NKey public key under _INBOX. Replies (publish acks, pull
// batches) arrive there, so a different holder of the same Account cannot
// subscribe to them (SEC-014). nats-server cannot rewrite a client's inbox, so
// the client must connect with nats.CustomInboxPrefix(InboxPrefix(key)); the
// default random _INBOX.<id> inbox is refused by the subscribe permission.
func InboxPrefix(userPublicKey string) string { return natsinbox.Prefix(userPublicKey) }

func inboxSubject(userPublicKey string) (string, error) {
	if !nkeys.IsValidPublicUserKey(userPublicKey) {
		return "", ErrInvalidUserKey
	}
	return InboxPrefix(userPublicKey) + ".>", nil
}

// StreamSubject is the subject a Topic's Stream captures. The Stream itself is
// named after the Topic.
func StreamSubject(topic string) string { return subjectPrefix + topic }

// PublisherPermissions lets the holder publish to one Topic and read its
// Stream's info, nothing else. It cannot subscribe to the Topic's data, create,
// change or purge anything, or touch any Consumer.
func PublisherPermissions(topic, userPublicKey string) (Permissions, error) {
	if err := ValidateName(topic); err != nil {
		return Permissions{}, err
	}
	inbox, err := inboxSubject(userPublicKey)
	if err != nil {
		return Permissions{}, fmt.Errorf("publisher permissions: %w", err)
	}
	return Permissions{
		PubAllow: []string{
			StreamSubject(topic),
			"$JS.API.STREAM.INFO." + topic,
		},
		SubAllow: []string{inbox},
	}, nil
}

// SubscriberPermissions lets the holder consume one Subscription (a durable
// pull Consumer of the Topic's Stream): fetch the next batch, read its info and
// acknowledge deliveries. It cannot publish data, and cannot manage, create or
// delete any Stream or Consumer.
//
// Acknowledgements are published to the reply subject of each delivered
// message. nats-server uses the v1 form $JS.ACK.<stream>.<consumer>.<delivery
// info> by default and the v2 form $JS.ACK.<domain>.<account hash>.<stream>.
// <consumer>.<delivery info> when the js_ack_fc_v2 feature flag is on; both are
// granted. In v2 the domain and account hash tokens are wildcards because the
// holder cannot know them; the stream and consumer tokens are always fixed.
func SubscriberPermissions(topic, subscription, userPublicKey string) (Permissions, error) {
	if err := ValidateName(topic); err != nil {
		return Permissions{}, err
	}
	if err := ValidateName(subscription); err != nil {
		return Permissions{}, err
	}
	inbox, err := inboxSubject(userPublicKey)
	if err != nil {
		return Permissions{}, fmt.Errorf("subscriber permissions: %w", err)
	}
	return Permissions{
		PubAllow: []string{
			"$JS.API.CONSUMER.MSG.NEXT." + topic + "." + subscription,
			"$JS.API.CONSUMER.INFO." + topic + "." + subscription,
			"$JS.ACK." + topic + "." + subscription + ".>",
			"$JS.ACK.*.*." + topic + "." + subscription + ".>",
		},
		SubAllow: []string{inbox},
	}, nil
}
