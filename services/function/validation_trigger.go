package function

import (
	"regexp"
	"strings"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	maxTriggers         = 10
	defaultTriggerBatch = 1
	maxTriggerBatch     = 100
	maxTriggerPathLen   = 1024
	defaultTriggerPath  = "/"
)

var (
	triggerNamePattern = regexp.MustCompile(`^[a-z]([-a-z0-9]{0,38}[a-z0-9])?$`)
	// pubsubNamePattern is the Topic and Subscription naming rule of the PubSub Service.
	pubsubNamePattern = regexp.MustCompile(`^[a-z]([-a-z0-9]{0,61}[a-z0-9])?$`)
)

// resolveTriggers validates the triggers and fills in the batch size and path a
// zero value stands for. Two triggers must not share a Subscription: the
// dispatcher would run two consumers on one durable Consumer and each
// message's Ack would race.
func resolveTriggers(triggers []paasv1beta1.FunctionTrigger) ([]paasv1beta1.FunctionTrigger, error) {
	if len(triggers) > maxTriggers {
		return nil, invalidArgument("triggers must have at most %d entries", maxTriggers)
	}
	names := make(map[string]struct{}, len(triggers))
	subscriptions := make(map[string]struct{}, len(triggers))
	out := make([]paasv1beta1.FunctionTrigger, 0, len(triggers))
	for _, tr := range triggers {
		if _, dup := names[tr.Name]; dup {
			return nil, invalidArgument("trigger name %q is duplicated", tr.Name)
		}
		names[tr.Name] = struct{}{}
		resolved, err := resolveTrigger(tr)
		if err != nil {
			return nil, err
		}
		key := resolved.Topic + "/" + resolved.Subscription
		if _, dup := subscriptions[key]; dup {
			return nil, invalidArgument("trigger %q reuses subscription %q of topic %q", tr.Name, tr.Subscription, tr.Topic)
		}
		subscriptions[key] = struct{}{}
		out = append(out, resolved)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func resolveTrigger(tr paasv1beta1.FunctionTrigger) (paasv1beta1.FunctionTrigger, error) {
	if !triggerNamePattern.MatchString(tr.Name) {
		return tr, invalidArgument("trigger name %q must be a DNS-1035 label of at most 40 characters", tr.Name)
	}
	if tr.Type != paasv1beta1.FunctionTriggerTypePubSub {
		return tr, invalidArgument("trigger %q type must be PubSub", tr.Name)
	}
	if !pubsubNamePattern.MatchString(tr.Topic) {
		return tr, invalidArgument("trigger %q topic must be 1-63 lowercase letters, digits or hyphens, starting with a letter", tr.Name)
	}
	if !pubsubNamePattern.MatchString(tr.Subscription) {
		return tr, invalidArgument("trigger %q subscription must be 1-63 lowercase letters, digits or hyphens, starting with a letter", tr.Name)
	}
	if tr.BatchSize < 0 || tr.BatchSize > maxTriggerBatch {
		return tr, invalidArgument("trigger %q batch_size must be between 1 and %d", tr.Name, maxTriggerBatch)
	}
	if tr.BatchSize == 0 {
		tr.BatchSize = defaultTriggerBatch
	}
	if tr.Path == "" {
		tr.Path = defaultTriggerPath
	}
	if len(tr.Path) > maxTriggerPathLen || !strings.HasPrefix(tr.Path, "/") {
		return tr, invalidArgument("trigger %q path must start with \"/\" and be at most %d characters", tr.Name, maxTriggerPathLen)
	}
	return tr, nil
}
